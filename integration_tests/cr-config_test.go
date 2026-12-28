package integration_tests

import (
	"context"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"

	"github.com/redhat-developer/rhdh-operator/pkg/utils"
	"github.com/redhat-developer/rhdh-operator/pkg/utils/kubeutils"

	"github.com/redhat-developer/rhdh-operator/pkg/model"

	"k8s.io/apimachinery/pkg/types"

	"github.com/redhat-developer/rhdh-operator/api"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = When("create backstage with CR configured", func() {

	var (
		ctx context.Context
		ns  string
	)

	BeforeEach(func() {
		ctx = context.Background()
		ns = createNamespace(ctx)
	})

	AfterEach(func() {
		deleteNamespace(ctx, ns)
	})

	It("creates Backstage with external configuration", func() {

		appConfig1 := generateConfigMap(ctx, k8sClient, "app-config1", ns, map[string]string{"key11": "app:"}, nil, nil)
		appConfig2 := generateConfigMap(ctx, k8sClient, "app-config2", ns, map[string]string{"key21": "app:"}, nil, nil)
		appConfig3 := generateConfigMap(
			ctx, k8sClient, "app-config3.dot", ns, map[string]string{"key.31": "app31:"}, nil, nil,
		)

		cmFile1 := generateConfigMap(ctx, k8sClient, "cm-file1", ns, map[string]string{"cm11": "11", "cm12": "12"}, nil, nil)
		cmFile2 := generateConfigMap(ctx, k8sClient, "cm-file2", ns, map[string]string{"cm21": "21", "cm22": "22"}, nil, nil)
		cmFile3 := generateConfigMap(ctx, k8sClient, "cm-file3.dot", ns, map[string]string{"cm.31": "31"}, nil, nil)
		cmFileWithPath := generateConfigMap(
			ctx, k8sClient, "cm-file-withpath", ns, map[string]string{"cm": "withpath"}, nil, nil,
		)

		secretFile1 := generateSecret(
			ctx, k8sClient, "secret-file1", ns, map[string]string{"sec11": "val11", "sec12": "val12"}, nil, nil,
		)
		secretFile2 := generateSecret(
			ctx, k8sClient, "secret-file2", ns, map[string]string{"sec21": "val21", "sec22": "val22"}, nil, nil,
		)
		secretFile3 := generateSecret(
			ctx, k8sClient, "secret-file3.dot", ns, map[string]string{"sec.31": "val31", "sec.32": "val22"}, nil, nil,
		)
		secretFileWithPath := generateSecret(
			ctx, k8sClient, "secret-file-withpath", ns, map[string]string{"secret": "withpath"}, nil, nil,
		)

		cmEnv1 := generateConfigMap(ctx, k8sClient, "cm-env1", ns, map[string]string{"cm11": "11", "cm12": "12"}, nil, nil)
		cmEnv2 := generateConfigMap(ctx, k8sClient, "cm-env2", ns, map[string]string{"cm21": "21", "cm22": "22"}, nil, nil)

		secretEnv1 := generateSecret(
			ctx, k8sClient, "secret-env1", ns, map[string]string{"sec11": "val11", "sec12": "val12"}, nil, nil,
		)
		_ = generateSecret(ctx, k8sClient, "secret-env2", ns, map[string]string{"sec21": "val21", "sec22": "val22"}, nil, nil)

		patch, _ := yaml.YAMLToJSON([]byte(`
spec:
  template:
    spec:
      containers:
        - name: sidecar
          image: busybox
`))
		bs := api.BackstageSpec{
			Deployment: &api.BackstageDeployment{
				Patch: &apiextensionsv1.JSON{Raw: patch},
			},
			Application: &api.Application{
				AppConfig: &api.AppConfig{
					MountPath: "/my/mount/path",
					ConfigMaps: []api.FileObjectRef{
						{Name: appConfig1},
						{Name: appConfig2, Key: "key21"},
						{Name: appConfig3},
					},
				},
				ExtraFiles: &api.ExtraFiles{
					MountPath: "/my/file/path",
					ConfigMaps: []api.FileObjectRef{
						{Name: cmFile1},
						{Name: cmFile2, Key: "cm21"},
						{Name: cmFile3, Containers: []string{"*"}},
						{Name: cmFileWithPath, MountPath: "/cm/file/withpath"},
					},
					Secrets: []api.FileObjectRef{
						{Name: secretFile1, Key: "sec11"},
						{Name: secretFile2, Key: "sec21"},
						{Name: secretFile3, Key: "sec.31", Containers: []string{"sidecar"}},
						{Name: secretFileWithPath, MountPath: "/secret/file/withpath"},
					},
				},
				ExtraEnvs: &api.ExtraEnvs{
					ConfigMaps: []api.EnvObjectRef{
						{Name: cmEnv1},
						{Name: cmEnv2, Key: "cm21", Containers: []string{"*"}},
					},
					Secrets: []api.EnvObjectRef{
						{Name: secretEnv1, Key: "sec11"},
					},
					Envs: []api.Env{
						{Name: "env1", Value: "val1"},
					},
				},
			},
		}

		backstageName := createAndReconcileBackstage(ctx, ns, bs, "")

		Eventually(func(g Gomega) {
			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).ShouldNot(HaveOccurred())

			podSpec := deploy.PodSpec()
			backstageContainer := backstageContainer(*podSpec)
			sidecarContainer := corev1.Container{}
			for i := range podSpec.Containers {
				if podSpec.Containers[i].Name == "sidecar" {
					sidecarContainer = podSpec.Containers[i]
					break
				}
			}

			By("checking if app-config volumes are added to PodSpec")
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret(appConfig1)).To(BeAddedAsVolumeToPodSpec(*podSpec))
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret(appConfig2)).To(BeAddedAsVolumeToPodSpec(*podSpec))
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret(appConfig3)).To(BeAddedAsVolumeToPodSpec(*podSpec))

			By("checking if app-config volumes are mounted to the Backstage container")
			g.Expect("/my/mount/path/key11").To(BeMountedToContainer(backstageContainer))
			// g.Expect("/my/mount/path/key12").To(BeMountedToContainer(backstageContainer))
			g.Expect("/my/mount/path/key21").To(BeMountedToContainer(backstageContainer))
			// g.Expect("/my/mount/path/key22").NotTo(BeMountedToContainer(backstageContainer))
			g.Expect("/my/mount/path/key.31").To(BeMountedToContainer(backstageContainer))

			By("checking if app-config args are added to the Backstage container")
			g.Expect("/my/mount/path/key11").To(BeAddedAsArgToContainer(backstageContainer))
			// g.Expect("/my/mount/path/key12").To(BeAddedAsArgToContainer(backstageContainer))
			g.Expect("/my/mount/path/key21").To(BeAddedAsArgToContainer(backstageContainer))
			// g.Expect("/my/mount/path/key22").NotTo(BeAddedAsArgToContainer(backstageContainer))
			g.Expect("/my/mount/path/key.31").To(BeAddedAsArgToContainer(backstageContainer))

			By("checking if extra-cm-file volumes are added to PodSpec")
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret(cmFile1)).To(BeAddedAsVolumeToPodSpec(*podSpec))
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret(cmFile2)).To(BeAddedAsVolumeToPodSpec(*podSpec))
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret(cmFile3)).To(BeAddedAsVolumeToPodSpec(*podSpec))

			By("checking if extra-cm-file volumes are mounted to the Backstage container")
			g.Expect("/my/file/path/cm11").To(BeMountedToContainer(backstageContainer))
			g.Expect("/my/file/path/cm12").To(BeMountedToContainer(backstageContainer))
			g.Expect("/my/file/path/cm21").To(BeMountedToContainer(backstageContainer))
			g.Expect("/my/file/path/cm22").NotTo(BeMountedToContainer(backstageContainer))
			g.Expect("/my/file/path/cm.31").To(BeMountedToContainer(backstageContainer))
			g.Expect("/my/file/path/cm.31").To(BeMountedToContainer(sidecarContainer))
			g.Expect("/cm/file/withpath").To(BeMountedToContainer(backstageContainer))

			By("checking if extra-secret-file volumes are added to PodSpec")
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret("secret-file1")).To(BeAddedAsVolumeToPodSpec(*podSpec))
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret("secret-file2")).To(BeAddedAsVolumeToPodSpec(*podSpec))
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret("secret-file3.dot")).To(BeAddedAsVolumeToPodSpec(*podSpec))

			By("checking if extra-secret-file volumes are mounted to the Backstage container")

			g.Expect("/my/file/path/sec11").To(BeMountedToContainer(backstageContainer))
			g.Expect("/my/file/path/sec12").NotTo(BeMountedToContainer(backstageContainer))
			g.Expect("/my/file/path/sec21").To(BeMountedToContainer(backstageContainer))
			g.Expect("/my/file/path/sec22").NotTo(BeMountedToContainer(backstageContainer))
			g.Expect("/my/file/path/sec.31").NotTo(BeMountedToContainer(backstageContainer))
			g.Expect("/my/file/path/sec.31").To(BeMountedToContainer(sidecarContainer))
			g.Expect("/secret/file/withpath").To(BeMountedToContainer(backstageContainer))

			By("checking if extra-envvars are injected to the Backstage container as EnvFrom")
			g.Expect("cm-env1").To(BeEnvFromForContainer(backstageContainer))

			By("checking if environment variables are injected to the Backstage container as EnvVar")
			g.Expect("env1").To(BeEnvVarForContainer(backstageContainer))
			g.Expect("cm21").To(BeEnvVarForContainer(sidecarContainer))
			g.Expect("cm21").To(BeEnvVarForContainer(backstageContainer))
			g.Expect("sec11").To(BeEnvVarForContainer(backstageContainer))

		}, time.Minute, time.Second).Should(Succeed(), controllerMessage())
	})

	It("generates label and annotation", func() {

		appConfig := generateConfigMap(ctx, k8sClient, "app-config1", ns, map[string]string{"key11": "app:"}, nil, nil)

		bs := api.BackstageSpec{
			Application: &api.Application{
				AppConfig: &api.AppConfig{
					ConfigMaps: []api.FileObjectRef{
						{Name: appConfig},
					},
				},
			},
		}

		backstageName := createAndReconcileBackstage(ctx, ns, bs, "")
		Eventually(func(g Gomega) {

			cm := &corev1.ConfigMap{}
			err := k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: appConfig}, cm)
			g.Expect(err).ShouldNot(HaveOccurred())

			g.Expect(cm.Labels).To(HaveLen(1))
			g.Expect(cm.Labels[model.ExtConfigSyncLabel]).To(Equal("true"))

			g.Expect(cm.Annotations).To(HaveLen(1))
			g.Expect(cm.Annotations[model.BackstageNameAnnotation]).To(Equal(backstageName))

		}, 10*time.Second, time.Second).Should(Succeed())

	})

	It("creates Backstage with spec.deployment.patch ", func() {

		bs2 := &api.Backstage{}

		err := readYamlFile("testdata/spec-deployment.yaml", bs2)
		Expect(err).To(Not(HaveOccurred()))

		backstageName := createAndReconcileBackstage(ctx, ns, bs2.Spec, "")

		Eventually(func(g Gomega) {
			By("creating Deployment ")
			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).To(Not(HaveOccurred()))
			var bscontainer corev1.Container
			for _, c := range deploy.PodSpec().Containers {

				if c.Name == "backstage-backend" {
					bscontainer = c
					break
				}
			}

			g.Expect(bscontainer).NotTo(BeNil())
			g.Expect(bscontainer.Image).To(HaveValue(Equal("busybox")))

			var bsvolume corev1.Volume
			for _, v := range deploy.PodSpec().Volumes {

				if v.Name == "my-volume" {
					bsvolume = v
					break
				}
			}

			g.Expect(bsvolume).NotTo(BeNil())
			g.Expect(bsvolume.Ephemeral).NotTo(BeNil())
			g.Expect(*bsvolume.Ephemeral.VolumeClaimTemplate.Spec.StorageClassName).To(Equal("special"))

		}, 10*time.Second, time.Second).Should(Succeed())

	})

	It("creates Backstage with spec.deployment.kind=StatefulSet ", func() {

		bs2 := &api.Backstage{
			Spec: api.BackstageSpec{
				Deployment: &api.BackstageDeployment{
					Kind: "StatefulSet",
				},
			},
		}

		backstageName := createAndReconcileBackstage(ctx, ns, bs2.Spec, "")

		Eventually(func(g Gomega) {
			By("get StatefulSet ")
			ss, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).To(Not(HaveOccurred()))
			gvk := kubeutils.GetObjectKind(ss.GetObject(), k8sClient.Scheme())
			g.Expect("StatefulSet").To(Equal(gvk.Kind))
		}, 30*time.Second, 2*time.Second).Should(Succeed())

	})

	It("failed Backstage with unknown spec.deployment.kind ", func() {

		bs2 := &api.Backstage{
			Spec: api.BackstageSpec{
				Deployment: &api.BackstageDeployment{
					Kind: "Unknown",
				},
			},
		}
		// should fail immediately
		_, err := createBackstage(ctx, bs2.Spec, ns, "")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("spec.deployment.kind: Unsupported value"))

	})

	It("changes strategy from RollingUpdate to Recreate", func() {

		if !*testEnv.UseExistingCluster {
			Skip("Skipped for not real cluster")
		}

		bs := api.BackstageSpec{}
		backstageName := createAndReconcileBackstage(ctx, ns, bs, "")
		Eventually(func(g Gomega) {

			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).ShouldNot(HaveOccurred())

			depl := deploy.GetObject().(*appsv1.Deployment)

			// initially should be RollingUpdate
			g.Expect(depl.Spec.Strategy.Type).To(Equal(appsv1.RollingUpdateDeploymentStrategyType))
		}, 10*time.Second, time.Second).Should(Succeed())

		Eventually(func(g Gomega) {
			patch, _ := yaml.YAMLToJSON([]byte(`
spec:
  strategy:
    type: Recreate
    rollingUpdate:
      $patch: delete
`))

			backstage := &api.Backstage{
				ObjectMeta: metav1.ObjectMeta{
					Name:      backstageName,
					Namespace: ns,
				},
				Spec: api.BackstageSpec{
					Deployment: &api.BackstageDeployment{
						Patch: &apiextensionsv1.JSON{Raw: patch},
					},
				},
			}

			err := k8sClient.Patch(ctx, backstage, client.Merge)
			g.Expect(err).ShouldNot(HaveOccurred())

			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).ShouldNot(HaveOccurred())

			depl := deploy.GetObject().(*appsv1.Deployment)
			g.Expect(depl.Spec.Strategy.Type).To(Equal(appsv1.RecreateDeploymentStrategyType))

		}, 20*time.Second, time.Second).Should(Succeed())

	})

	It("creates Backstage with inline app-config (with and without injectionOrder)", func() {

		inlineYAML := `app:
  title: My Inline App
  baseUrl: http://localhost:3000
backend:
  baseUrl: http://localhost:7007
  listen:
    port: 7007`

		// Create spec ConfigMaps for testing order
		appConfigBefore := generateConfigMap(ctx, k8sClient, "app-config-before", ns,
			map[string]string{"before.yaml": "app:"}, nil, nil)
		appConfigAfter := generateConfigMap(ctx, k8sClient, "app-config-after", ns,
			map[string]string{"after.yaml": "app:"}, nil, nil)

		postSpec := model.InjectionOrderPostSpec
		bs := api.BackstageSpec{
			Application: &api.Application{
				AppConfig: &api.AppConfig{
					Inline: &inlineYAML,
					ConfigMaps: []api.FileObjectRef{
						{Name: appConfigBefore},                           // Phase 1: before inline
						{Name: appConfigAfter, InjectionOrder: &postSpec}, // Phase 3: after inline
					},
				},
			},
		}

		backstageName := createAndReconcileBackstage(ctx, ns, bs, "")

		Eventually(func(g Gomega) {
			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).ShouldNot(HaveOccurred())

			podSpec := deploy.PodSpec()
			backstageContainer := backstageContainer(*podSpec)

			By("checking if inline ConfigMap is created")
			inlineCMName := model.DefaultMultiObjectName("appconfig", backstageName, model.InlineAppConfigName)
			cm := &corev1.ConfigMap{}
			err = k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: inlineCMName}, cm)
			g.Expect(err).ShouldNot(HaveOccurred())

			By("checking if inline ConfigMap contains correct data")
			g.Expect(cm.Data).To(HaveKey(model.InlineAppConfigFile))
			g.Expect(cm.Data[model.InlineAppConfigFile]).To(Equal(inlineYAML))

			By("checking if inline ConfigMap volume is added to PodSpec")
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret(inlineCMName)).To(BeAddedAsVolumeToPodSpec(*podSpec))

			By("checking if inline ConfigMap is mounted to the Backstage container")
			g.Expect("/opt/app-root/src/" + model.InlineAppConfigFile).To(BeMountedToContainer(backstageContainer))

			By("checking if inline app-config arg is added to the Backstage container")
			g.Expect("/opt/app-root/src/" + model.InlineAppConfigFile).To(BeAddedAsArgToContainer(backstageContainer))

			By("verifying three-phase merge order in --config args")
			args := backstageContainer.Args
			positions := make(map[string]int)
			for i, arg := range args {
				switch arg {
				case "/opt/app-root/src/before.yaml":
					positions["before"] = i
				case "/opt/app-root/src/" + model.InlineAppConfigFile:
					positions["inline"] = i
				case "/opt/app-root/src/after.yaml":
					positions["after"] = i
				}
			}

			// Verify order: before → inline → after
			g.Expect(positions["before"]).To(BeNumerically("<", positions["inline"]),
				"spec ConfigMap without injectionOrder should come before inline")
			g.Expect(positions["inline"]).To(BeNumerically("<", positions["after"]),
				"inline should come before spec ConfigMap with injectionOrder: post-spec")

		}, time.Minute, time.Second).Should(Succeed(), controllerMessage())
	})
})
