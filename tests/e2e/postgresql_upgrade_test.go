package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/redhat-developer/rhdh-operator/tests/helper"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	postgresqlSourceImage   = "postgresql-15"
	postgresqlSourceVersion = "15."
	postgresqlTargetImage   = "postgresql-18"
	postgresqlTargetVersion = "18."
	postgresqlProofDatabase = "backstage_plugin_catalog"
	postgresqlProofValue    = "postgresql-15-to-18"
)

type postgresqlUpgradeState struct {
	dumpPath        string
	postgresPodUID  string
	pvcUID          string
	secretUID       string
	backstagePodUID string
	databases       []postgresqlDatabase
}

type postgresqlDatabase struct {
	Name           string `json:"name"`
	Encoding       string `json:"encoding"`
	LocaleProvider string `json:"locale_provider"`
	Collate        string `json:"collate"`
	Ctype          string `json:"ctype"`
}

func logPostgresqlUpgradeCheckpoint(name string, fields ...string) {
	checkpoint := "postgresql-upgrade: " + name
	if len(fields) > 0 {
		checkpoint += " " + strings.Join(fields, " ")
	}
	fmt.Println(checkpoint)
}

func postgresqlUpgradeDiagnostics(namespace, crName string) string {
	crLabel := fmt.Sprintf("rhdh.redhat.com/app=backstage-%s", crName)
	postgresqlLabel := fmt.Sprintf("rhdh.redhat.com/app=%s", postgresqlStatefulSetName(crName))
	return fmt.Sprintf(
		"=== PostgreSQL upgrade diagnostics ===\n"+
			"=== Operator and operand logs ===\n%s"+
			"=== Backstage description ===\n%s"+
			"=== Backstage init container logs ===\n%s"+
			"=== PostgreSQL logs ===\n%s"+
			"=== PostgreSQL description ===\n%s",
		fetchOperatorAndOperandLogs(managerPodLabel, namespace, crLabel),
		describePod(namespace, crLabel),
		postgresqlUpgradeInitContainerLogs(namespace, crLabel),
		getPodLogs(namespace, "", postgresqlLabel),
		describePod(namespace, postgresqlLabel),
	)
}

func postgresqlUpgradeInitContainerLogs(namespace, label string) string {
	out, err := helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "get", "pods", "-l", label,
		"-o", `jsonpath={range .items[*]}{.metadata.name}{" "}{range .spec.initContainers[*]}{.name}{" "}{end}{"\n"}{end}`))
	if err != nil {
		return fmt.Sprintf("Failed to list Backstage init containers: %v\n%s\n", err, out)
	}

	var logs strings.Builder
	for _, line := range helper.GetNonEmptyLines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		for _, container := range fields[1:] {
			for _, previous := range []bool{false, true} {
				fmt.Fprintf(&logs, "=== %s/%s (previous=%t) ===\n", fields[0], container, previous)
				output, logErr := helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "logs", fields[0],
					"-c", container, "--tail=100", fmt.Sprintf("--previous=%t", previous)))
				logs.Write(output)
				if logErr != nil {
					fmt.Fprintf(&logs, "\nFailed to collect container logs: %v\n", logErr)
				}
			}
		}
	}
	return logs.String()
}

func preparePostgresqlUpgrade(namespace, crName string) *postgresqlUpgradeState {
	state := &postgresqlUpgradeState{}
	postgresPod := waitForPostgresql(namespace, crName, postgresqlSourceImage, postgresqlSourceVersion)
	By("waiting for source Backstage readiness before inspecting application databases")
	state.backstagePodUID = readyPodUID(namespace, fmt.Sprintf("rhdh.redhat.com/app=backstage-%s", crName))
	state.databases = postgresqlDatabases(namespace, postgresPod)
	Expect(state.databases).To(ContainElement(HaveField("Name", postgresqlProofDatabase)))
	logPostgresqlUpgradeCheckpoint("database-locales-recorded", fmt.Sprintf("databases=%+v", state.databases))

	By("seeding data that must survive the PostgreSQL upgrade")
	_, err := runPostgresqlSQL(namespace, postgresPod, postgresqlProofDatabase, `
CREATE TABLE public.rhdh_postgresql_upgrade_test (marker text PRIMARY KEY);
INSERT INTO public.rhdh_postgresql_upgrade_test VALUES ('`+postgresqlProofValue+`');`)
	Expect(err).NotTo(HaveOccurred())
	Expect(queryPostgresqlUpgradeProof(namespace, postgresPod)).To(Equal(postgresqlProofValue))

	state.postgresPodUID = resourceUID(namespace, "pod", postgresPod)
	state.pvcUID = resourceUID(namespace, "pvc", postgresqlPVCName(crName))
	state.secretUID = resourceUID(namespace, "secret", postgresqlSecretName(crName))
	logPostgresqlUpgradeCheckpoint("source-ready",
		fmt.Sprintf("pod=%s", postgresPod),
		fmt.Sprintf("podUID=%s", state.postgresPodUID),
		fmt.Sprintf("pvcUID=%s", state.pvcUID),
		fmt.Sprintf("secretUID=%s", state.secretUID),
		fmt.Sprintf("backstagePodUID=%s", state.backstagePodUID),
		fmt.Sprintf("databases=%d", len(state.databases)),
		fmt.Sprintf("proofDatabase=%s", postgresqlProofDatabase),
		fmt.Sprintf("proofValue=%s", postgresqlProofValue),
	)

	By("stopping Backstage before taking the PostgreSQL dump")
	setBackstageReplicas(namespace, crName, 0)
	waitForNoPods(namespace, fmt.Sprintf("rhdh.redhat.com/app=backstage-%s", crName))

	By("dumping all PostgreSQL 15 databases and roles")
	state.dumpPath = dumpPostgresql(namespace, postgresPod)

	return state
}

func completePostgresqlUpgrade(namespace, crName string, state *postgresqlUpgradeState) {
	statefulSetName := postgresqlStatefulSetName(crName)

	By("waiting for the upgraded operator to select the PostgreSQL 18 image")
	Eventually(func(g Gomega) {
		out, err := helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "get", "statefulset",
			statefulSetName, "-o", "jsonpath={.spec.template.spec.containers[0].image}"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(strings.TrimSpace(string(out))).To(ContainSubstring(postgresqlTargetImage))
	}, 5*time.Minute, 5*time.Second).Should(Succeed())

	operatorScaledDown := false
	DeferCleanup(func() {
		if operatorScaledDown {
			if err := scaleDeploymentCommand(_namespace, "rhdh-operator", 1); err != nil {
				GinkgoWriter.Printf("Warning: failed to restore the operator replica: %v\n", err)
			}
		}
	})

	By("stopping the operator while replacing the PostgreSQL volume")
	scaleDeployment(_namespace, "rhdh-operator", 0)
	operatorScaledDown = true
	waitForNoPods(_namespace, managerPodLabel)

	By("deleting the PostgreSQL 15 StatefulSet and persistent volume")
	deleteResource(namespace, "statefulset", statefulSetName)
	deleteResource(namespace, "pvc", postgresqlPVCName(crName))
	Expect(resourceUID(namespace, "secret", postgresqlSecretName(crName))).To(Equal(state.secretUID))

	By("restarting the operator to provision a fresh PostgreSQL 18 database")
	scaleDeployment(_namespace, "rhdh-operator", 1)
	operatorScaledDown = false
	waitForOperatorRollout()
	EventuallyWithOffset(1, verifyControllerUp, 5*time.Minute, 5*time.Second).
		WithArguments(managerPodLabel).Should(Succeed())

	postgresPod := waitForPostgresql(namespace, crName, postgresqlTargetImage, postgresqlTargetVersion)
	targetPostgresPodUID := resourceUID(namespace, "pod", postgresPod)
	targetPVCUID := resourceUID(namespace, "pvc", postgresqlPVCName(crName))
	targetSecretUID := resourceUID(namespace, "secret", postgresqlSecretName(crName))
	Expect(targetPostgresPodUID).NotTo(Equal(state.postgresPodUID))
	Expect(targetPVCUID).NotTo(Equal(state.pvcUID))
	Expect(targetSecretUID).To(Equal(state.secretUID))
	logPostgresqlUpgradeCheckpoint("target-ready",
		fmt.Sprintf("pod=%s", postgresPod),
		fmt.Sprintf("previousPodUID=%s", state.postgresPodUID),
		fmt.Sprintf("podUID=%s", targetPostgresPodUID),
		fmt.Sprintf("previousPVCUID=%s", state.pvcUID),
		fmt.Sprintf("pvcUID=%s", targetPVCUID),
		fmt.Sprintf("secretUID=%s", targetSecretUID),
		"secretPreserved=true",
	)

	By("restoring the PostgreSQL 15 dump into PostgreSQL 18")
	restorePostgresql(namespace, postgresPod, state.dumpPath)
	restoredDatabases := postgresqlDatabases(namespace, postgresPod)
	Expect(restoredDatabases).To(
		Equal(state.databases), "restored database names, encodings, and locales must match the source")
	logPostgresqlUpgradeCheckpoint("database-locales-verified", fmt.Sprintf("databases=%d", len(restoredDatabases)))
	expectNoPostgresqlCollationMismatches(namespace, postgresPod)
	Expect(queryPostgresqlUpgradeProof(namespace, postgresPod)).To(Equal(postgresqlProofValue))
	logPostgresqlUpgradeCheckpoint("restore-verified",
		fmt.Sprintf("databases=%d", len(restoredDatabases)),
		fmt.Sprintf("proofDatabase=%s", postgresqlProofDatabase),
		fmt.Sprintf("proofValue=%s", postgresqlProofValue),
	)

	By("starting Backstage against the restored PostgreSQL 18 database")
	setBackstageReplicas(namespace, crName, 1)
	waitForBackstagePodReplacement(namespace, crName, state.backstagePodUID)
}

func waitForPostgresql(namespace, crName, imageSubstring, versionPrefix string) string {
	var podName string
	label := fmt.Sprintf("rhdh.redhat.com/app=%s", postgresqlStatefulSetName(crName))

	Eventually(func(g Gomega) {
		out, err := helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "get", "pods", "-l", label,
			"-o", "go-template={{ range .items }}{{ if not .metadata.deletionTimestamp }}"+
				"{{ .metadata.name }}{{ \"\\n\" }}{{ end }}{{ end }}"))
		g.Expect(err).NotTo(HaveOccurred())
		podNames := helper.GetNonEmptyLines(string(out))
		g.Expect(podNames).To(HaveLen(1))
		podName = podNames[0]

		out, err = helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "get", "pod", podName,
			"-o", `jsonpath={.status.conditions[?(@.type=="Ready")].status}`))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(strings.TrimSpace(string(out))).To(Equal("True"))

		out, err = helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "get", "pod", podName,
			"-o", "jsonpath={.spec.containers[0].image}"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(strings.TrimSpace(string(out))).To(ContainSubstring(imageSubstring))

		out, err = helper.Run(postgresqlSQLCommand(namespace, podName, "postgres", "-tA", "-c", "SHOW server_version;"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(strings.TrimSpace(string(out))).To(HavePrefix(versionPrefix))
	}, 10*time.Minute, 10*time.Second).Should(Succeed())

	return podName
}

func postgresqlSQLCommand(namespace, podName, database string, args ...string) *exec.Cmd {
	return buildPostgresqlSQLCommand(namespace, podName, database, false, args...)
}

func postgresqlSQLCommandWithStdin(namespace, podName, database string, args ...string) *exec.Cmd {
	return buildPostgresqlSQLCommand(namespace, podName, database, true, args...)
}

func buildPostgresqlSQLCommand(namespace, podName, database string, withStdin bool, args ...string) *exec.Cmd {
	commandArgs := []string{"-n", namespace, "exec"}
	if withStdin {
		commandArgs = append(commandArgs, "-i")
	}
	commandArgs = append(commandArgs,
		podName, "--",
		"psql", "-X", "-U", "postgres", "-d", database,
	)
	commandArgs = append(commandArgs, args...)
	return exec.Command(helper.GetPlatformTool(), commandArgs...)
}

func runPostgresqlSQL(namespace, podName, database, sql string) ([]byte, error) {
	return helper.Run(postgresqlSQLCommand(namespace, podName, database,
		"-v", "ON_ERROR_STOP=1", "-c", sql))
}

func queryPostgresqlUpgradeProof(namespace, podName string) string {
	out, err := helper.Run(postgresqlSQLCommand(namespace, podName, postgresqlProofDatabase,
		"-tA", "-v", "ON_ERROR_STOP=1", "-c", "SELECT marker FROM public.rhdh_postgresql_upgrade_test;"))
	Expect(err).NotTo(HaveOccurred())
	return strings.TrimSpace(string(out))
}

func dumpPostgresql(namespace, podName string) string {
	dumpFile, err := os.CreateTemp("", "rhdh-postgresql-15-*.sql")
	Expect(err).NotTo(HaveOccurred())
	dumpPath := dumpFile.Name()
	DeferCleanup(func() {
		Expect(os.Remove(dumpPath)).To(Succeed())
	})

	var stderr bytes.Buffer
	cmd := exec.Command(helper.GetPlatformTool(), "-n", namespace, "exec", podName, "--", "pg_dumpall", "-U", "postgres")
	err = runCommand(cmd, nil, dumpFile, io.MultiWriter(GinkgoWriter, &stderr))
	closeErr := dumpFile.Close()
	Expect(err).NotTo(HaveOccurred(), stderr.String())
	Expect(closeErr).NotTo(HaveOccurred())

	info, err := os.Stat(dumpPath)
	Expect(err).NotTo(HaveOccurred())
	Expect(info.Size()).To(BeNumerically(">", 0))
	logPostgresqlUpgradeCheckpoint("dump-created", fmt.Sprintf("bytes=%d", info.Size()))
	return dumpPath
}

func restorePostgresql(namespace, podName, dumpPath string) {
	dumpFile, err := os.Open(dumpPath)
	Expect(err).NotTo(HaveOccurred())
	defer func() {
		Expect(dumpFile.Close()).To(Succeed())
	}()

	var stdout, stderr bytes.Buffer
	cmd := postgresqlSQLCommandWithStdin(namespace, podName, "postgres", "-v", "ON_ERROR_STOP=0", "--quiet")
	err = runCommand(cmd, dumpFile, io.MultiWriter(GinkgoWriter, &stdout), io.MultiWriter(GinkgoWriter, &stderr))
	Expect(err).NotTo(HaveOccurred(), stderr.String())

	Expect(validatePostgresqlRestoreErrors(stderr.String())).To(Succeed())
}

func validatePostgresqlRestoreErrors(stderr string) error {
	errorLines := make([]string, 0)
	for _, line := range strings.Split(stderr, "\n") {
		lowerLine := strings.ToLower(line)
		if strings.Contains(line, "ERROR:") || strings.Contains(line, "FATAL:") ||
			strings.Contains(lowerLine, "psql: error:") {
			errorLines = append(errorLines, strings.TrimSpace(line))
		}
	}
	if len(errorLines) != 1 {
		if len(errorLines) == 0 {
			return fmt.Errorf("expected one bootstrap role conflict, got none")
		}
		return fmt.Errorf("unexpected PostgreSQL restore errors: %s", strings.Join(errorLines, "; "))
	}
	if !regexp.MustCompile(`^ERROR:\s+role "postgres" already exists$`).MatchString(errorLines[0]) {
		return fmt.Errorf("unexpected PostgreSQL restore errors: %s", errorLines[0])
	}
	return nil
}

func postgresqlDatabases(namespace, podName string) []postgresqlDatabase {
	out, err := helper.Run(postgresqlSQLCommand(namespace, podName, "postgres",
		"-tA", "-v", "ON_ERROR_STOP=1", "-c", `
SELECT json_agg(database_metadata ORDER BY name)
FROM (
  SELECT datname AS name, pg_encoding_to_char(encoding) AS encoding,
         datlocprovider AS locale_provider, datcollate AS collate, datctype AS ctype
  FROM pg_database
  WHERE NOT datistemplate
) AS database_metadata;`))
	Expect(err).NotTo(HaveOccurred())
	var databases []postgresqlDatabase
	Expect(json.Unmarshal(out, &databases)).To(Succeed())
	return databases
}

// expectNoPostgresqlCollationMismatches fails when a database records a
// collation version different from the one the target image provides.
// A logical restore rebuilds indexes and records the target collation
// versions, so refreshing here would hide a problem instead of detecting it.
func expectNoPostgresqlCollationMismatches(namespace, podName string) {
	out, err := helper.Run(postgresqlSQLCommand(namespace, podName, "postgres",
		"-tA", "-v", "ON_ERROR_STOP=1", "-c",
		"SELECT datname FROM pg_database WHERE datallowconn "+
			"AND datcollversion IS DISTINCT FROM pg_database_collation_actual_version(oid) "+
			"ORDER BY datname;"))
	Expect(err).NotTo(HaveOccurred())
	Expect(helper.GetNonEmptyLines(string(out))).To(BeEmpty(),
		"databases with a collation version mismatch; rebuild affected indexes, "+
			"then run ALTER DATABASE ... REFRESH COLLATION VERSION")
	logPostgresqlUpgradeCheckpoint("collations-verified")
}

func runCommand(cmd *exec.Cmd, stdin io.Reader, stdout, stderr io.Writer) error {
	projectDir, err := helper.GetProjectDir()
	if err != nil {
		return err
	}
	cmd.Dir = projectDir
	cmd.Env = os.Environ()
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	GinkgoWriter.Printf("running: %s\n", strings.Join(cmd.Args, " "))
	return cmd.Run()
}

func setBackstageReplicas(namespace, crName string, replicas int) {
	patch := fmt.Sprintf(`{"spec":{"deployment":{"patch":{"spec":{"replicas":%d}}}}}`, replicas)
	err := helper.PatchBackstageCR(namespace, crName, patch, "merge")
	Expect(err).NotTo(HaveOccurred())
}

func scaleDeployment(namespace, name string, replicas int) {
	err := scaleDeploymentCommand(namespace, name, replicas)
	Expect(err).NotTo(HaveOccurred())
}

func scaleDeploymentCommand(namespace, name string, replicas int) error {
	_, err := helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "scale", "deployment", name,
		fmt.Sprintf("--replicas=%d", replicas)))
	return err
}

func waitForNoPods(namespace, label string) {
	Eventually(func(g Gomega) {
		out, err := helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "get", "pods", "-l", label,
			"-o", "name"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(strings.TrimSpace(string(out))).To(BeEmpty())
	}, 5*time.Minute, 5*time.Second).Should(Succeed())
}

func deleteResource(namespace, kind, name string) {
	_, err := helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "delete", kind, name,
		"--wait=true", "--timeout=5m"))
	Expect(err).NotTo(HaveOccurred())
}

func resourceUID(namespace, kind, name string) string {
	out, err := helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "get", kind, name,
		"-o", "jsonpath={.metadata.uid}"))
	Expect(err).NotTo(HaveOccurred())
	uid := strings.TrimSpace(string(out))
	Expect(uid).NotTo(BeEmpty())
	return uid
}

func readyPodUID(namespace, label string) string {
	var uid string
	Eventually(func(g Gomega) {
		out, err := helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "get", "pods", "-l", label,
			"-o", `jsonpath={range .items[?(@.status.phase=="Running")]}`+
				`{.metadata.uid}{" "}{.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}`))
		g.Expect(err).NotTo(HaveOccurred())
		lines := helper.GetNonEmptyLines(string(out))
		g.Expect(lines).To(HaveLen(1))
		fields := strings.Fields(lines[0])
		g.Expect(fields).To(HaveLen(2))
		g.Expect(fields[1]).To(Equal("True"))
		uid = fields[0]
	}, 10*time.Minute, 10*time.Second).Should(Succeed())
	return uid
}

func waitForBackstagePodReplacement(namespace, crName, previousUID string) {
	label := fmt.Sprintf("rhdh.redhat.com/app=backstage-%s", crName)
	var replacementUID string
	Eventually(func(g Gomega) {
		out, err := helper.Run(exec.Command(helper.GetPlatformTool(), "-n", namespace, "get", "pods", "-l", label,
			"-o", `jsonpath={range .items[*]}{.metadata.uid}{" "}`+
				`{.status.phase}{" "}{.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}`))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(string(out)).NotTo(ContainSubstring(previousUID))
		lines := helper.GetNonEmptyLines(string(out))
		g.Expect(lines).To(HaveLen(1))
		fields := strings.Fields(lines[0])
		g.Expect(fields).To(HaveLen(3))
		g.Expect(fields[0]).NotTo(Equal(previousUID))
		g.Expect(fields[1]).To(Equal("Running"))
		g.Expect(fields[2]).To(Equal("True"))
		replacementUID = fields[0]
	}, 15*time.Minute, 10*time.Second).Should(Succeed())
	logPostgresqlUpgradeCheckpoint("backstage-ready",
		fmt.Sprintf("previousPodUID=%s", previousUID),
		fmt.Sprintf("podUID=%s", replacementUID),
	)
}

func postgresqlStatefulSetName(crName string) string {
	return fmt.Sprintf("backstage-psql-%s", crName)
}

func postgresqlPVCName(crName string) string {
	return fmt.Sprintf("data-%s-0", postgresqlStatefulSetName(crName))
}

func postgresqlSecretName(crName string) string {
	return fmt.Sprintf("backstage-psql-secret-%s", crName)
}
