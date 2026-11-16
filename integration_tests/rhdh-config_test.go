package integration_tests

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/redhat-developer/rhdh-operator/api/v1alpha5"
	"github.com/redhat-developer/rhdh-operator/pkg/utils"
	appsv1 "k8s.io/api/apps/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/yaml"

	"github.com/redhat-developer/rhdh-operator/pkg/model"

	"github.com/redhat-developer/rhdh-operator/api"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = When("create default rhdh", func() {

	It("tests rhdh config", func() {

		if !isProfile("rhdh") {
			Skip("Skipped for non rhdh config")
		}

		ctx := context.Background()
		ns := createNamespace(ctx)
		backstageName := createAndReconcileBackstage(ctx, ns, api.BackstageSpec{}, "")
		defAppConfigName := model.DefaultMultiObjectName("appconfig", backstageName, "default-appconfig")

		Eventually(func(g Gomega) {
			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).ShouldNot(HaveOccurred(), controllerMessage())

			ss := &appsv1.StatefulSet{}
			err = k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: model.DbStatefulSetName(backstageName)}, ss)
			g.Expect(err).ShouldNot(HaveOccurred(), controllerMessage())

			serv := &corev1.Service{}
			err = k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: model.ServiceName(backstageName)}, serv)
			g.Expect(err).ShouldNot(HaveOccurred(), controllerMessage())

			dpCm := &corev1.ConfigMap{}
			err = k8sClient.Get(
				ctx, types.NamespacedName{Namespace: ns, Name: model.DynamicPluginsDefaultName(backstageName)}, dpCm,
			)
			g.Expect(err).ShouldNot(HaveOccurred())

			var appConfigCm corev1.ConfigMap
			err = k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: defAppConfigName}, &appConfigCm)
			g.Expect(err).ShouldNot(HaveOccurred())

			// no intelligent-assistant
			// g.Expect(deploy.PodSpec().InitContainers).To(HaveLen(1))
			// with intelligent-assistant
			// g.Expect(deploy.PodSpec().InitContainers).To(HaveLen(2))

			if !model.IsOperatorDPProcessing() {

				_, initCont := model.DynamicPluginsInitContainer(deploy.PodSpec().InitContainers)

				initContainerExpectedVolumeMounts := []corev1.VolumeMount{
					{
						Name:      "dynamic-plugins-root",
						MountPath: "/dynamic-plugins-root",
						SubPath:   "",
					},
					{
						Name:      model.DefaultMultiObjectName("files", backstageName, "dynamic-plugins-npmrc"),
						MountPath: "/opt/app-root/src/.npmrc.dynamic-plugins",
						SubPath:   "",
					},
					// TODO - configure this when have defined dynamic plugins OCI registry
					{
						Name:      "dynamic-plugins-registry-auth",
						MountPath: "/opt/app-root/src/.config/containers",
						SubPath:   "",
					},
					{
						Name:      "npmcacache",
						MountPath: "/opt/app-root/src/.npm/_cacache",
						SubPath:   "",
					},
					{
						Name:      utils.GenerateVolumeNameFromCmOrSecret(model.DynamicPluginsDefaultName(backstageName)),
						MountPath: "/opt/app-root/src/dynamic-plugins.yaml",
						SubPath:   "dynamic-plugins.yaml",
					},
					{
						Name:      "extensions-catalog",
						MountPath: "/extensions",
					},
					{
						Name:      "temp",
						MountPath: "/tmp",
						SubPath:   "",
					},
				}

				g.Expect(initCont.VolumeMounts).To(HaveLen(len(initContainerExpectedVolumeMounts)))

				for _, evm := range initContainerExpectedVolumeMounts {
					found := false
					for _, vm := range initCont.VolumeMounts {
						if vm.Name == evm.Name {
							found = true
							g.Expect(vm.MountPath).To(Equal(evm.MountPath))
							g.Expect(vm.SubPath).To(Equal(evm.SubPath))
						}
					}
					g.Expect(found).To(BeTrue())
				}

				g.Expect(initCont.Env[0].Name).To(Equal("NPM_CONFIG_USERCONFIG"))
				g.Expect(initCont.Env[0].Value).To(Equal("/opt/app-root/src/.npmrc.dynamic-plugins/.npmrc"))
			}

			// no default intelligent-assistant
			// g.Expect(deploy.PodSpec().Volumes).To(HaveLen(8))
			// g.Expect(deploy.PodSpec().Containers).To(HaveLen(1))

			// including default intelligent-assistant flavour
			// TODO restore it
			// g.Expect(deploy.PodSpec().Volumes).To(HaveLen(13))
			// g.Expect(deploy.PodSpec().Containers).To(HaveLen(7))

			mainContainerExpectedVolumeMounts := []corev1.VolumeMount{
				{
					Name:      "dynamic-plugins-root",
					MountPath: "/opt/app-root/src/dynamic-plugins-root",
				},
				{
					Name:      model.DefaultMultiObjectName("appconfig", backstageName, "default-appconfig"),
					MountPath: "/opt/app-root/src/default.app-config.yaml",
					SubPath:   "default.app-config.yaml",
				},
				{
					Name:      "extensions-catalog",
					MountPath: "/extensions",
				},
				{
					Name:      "temp",
					MountPath: "/tmp",
				},
			}

			mainCont := backstageContainer(*deploy.PodSpec())
			g.Expect(mainCont.Args[0]).To(Equal("--config"))

			if model.IsOperatorDPProcessing() {
				// With OperatorDPProcessing
				g.Expect(mainCont.Args).To(HaveLen(4))
				g.Expect(mainCont.Args[1]).To(Equal("/opt/app-root/src/app-config.dynamic-plugins.yaml"))
				g.Expect(mainCont.Args[3]).To(Equal("/opt/app-root/src/default.app-config.yaml"))
				mainContainerExpectedVolumeMounts = append(mainContainerExpectedVolumeMounts, corev1.VolumeMount{
					Name:      model.DefaultMultiObjectName("appconfig", backstageName, "plugins-appconfig"),
					MountPath: "/opt/app-root/src/app-config.dynamic-plugins.yaml",
					SubPath:   "app-config.dynamic-plugins.yaml",
				})
			} else {
				// Without OperatorDPProcessing
				g.Expect(mainCont.Args).To(HaveLen(4))
				g.Expect(mainCont.Args[1]).To(Equal("dynamic-plugins-root/app-config.dynamic-plugins.yaml"))
				g.Expect(mainCont.Args[3]).To(Equal("/opt/app-root/src/default.app-config.yaml"))
			}

			g.Expect(mainCont.VolumeMounts).To(HaveLen(len(mainContainerExpectedVolumeMounts)))

			for _, evm := range mainContainerExpectedVolumeMounts {
				found := false
				for _, vm := range mainCont.VolumeMounts {
					if evm.MountPath == vm.MountPath {
						found = true
						g.Expect(vm.Name).To(Equal(evm.Name))
						g.Expect(vm.SubPath).To(Equal(evm.SubPath))
					}
				}
				g.Expect(found).To(BeTrue())
			}

			if currentPlatform.IsOpenshift() {
				// no patch, so default
				By("not applying any platform-specific patches", func() {
					g.Expect(deploy.PodSpec().SecurityContext.FSGroup).To(BeNil())
					g.Expect(ss.Spec.Template.Spec.SecurityContext.FSGroup).To(BeNil())
					g.Expect(serv.Spec.Type).To(Equal(corev1.ServiceTypeClusterIP))
				})

				By("updating the baseUrls in the default app-config CM (RHIDP-6192)", func() {
					g.Expect(appConfigCm).To(
						HaveAppConfigBaseUrl(MatchRegexp(fmt.Sprintf(`^https://%s-%s.+`, model.RouteName(backstageName), ns))))
				})
			} else {
				// k8s (patched)
				By("applying k8s-specific patches for security context", func() {
					g.Expect(deploy.PodSpec().SecurityContext.FSGroup).To(Not(BeNil()))
					g.Expect(ss.Spec.Template.Spec.SecurityContext.FSGroup).To(Not(BeNil()))
					g.Expect(serv.Spec.Type).To(Equal(corev1.ServiceTypeNodePort))
				})

				By("not updating the baseUrls in the default app-config CM", func() {
					g.Expect(appConfigCm).To(HaveAppConfigBaseUrl(BeEmpty()))
				})
			}

			By("creating NetworkPolicies for the backend")
			npList := &networkingv1.NetworkPolicyList{}
			err = k8sClient.List(ctx, npList, client.InNamespace(ns),
				client.MatchingLabels{model.BackstageAppLabel: utils.BackstageAppLabelValue(backstageName)})
			g.Expect(err).ShouldNot(HaveOccurred())
			g.Expect(len(npList.Items)).To(BeNumerically(">=", 6))

			By("creating NetworkPolicies for the local database")
			dbNpList := &networkingv1.NetworkPolicyList{}
			err = k8sClient.List(ctx, dbNpList, client.InNamespace(ns),
				client.MatchingLabels{model.BackstageAppLabel: utils.BackstageDbAppLabelValue(backstageName)})
			g.Expect(err).ShouldNot(HaveOccurred())
			g.Expect(len(dbNpList.Items)).To(BeNumerically(">=", 3))

		}, 20*time.Second, time.Second).Should(Succeed())

		deleteNamespace(ctx, ns)
	})

	It("replaces dynamic-plugins-root volume", func() {

		// This test relies on the fact that RHDH default config for deployment contains
		//       volumes:
		//        - ephemeral:
		//          name: dynamic-plugins-root
		// and check if it replaced with one defined in spec.deployment

		ctx := context.Background()
		ns := createNamespace(ctx)
		bs2 := &api.Backstage{}

		err := readYamlFile("testdata/rhdh-replace-dynaplugin-root.yaml", bs2)
		Expect(err).To(Not(HaveOccurred()))

		backstageName := createAndReconcileBackstage(ctx, ns, bs2.Spec, "")

		Eventually(func(g Gomega) {
			By("getting the Pod ")
			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			// bpod, err := getBackstagePod(ctx, k8sClient, ns, backstageName)
			g.Expect(err).To(Not(HaveOccurred()))

			var bsvolume *corev1.Volume
			for _, v := range deploy.PodSpec().Volumes {

				if v.Name == "dynamic-plugins-root" {
					bsvolume = &v
					break
				}
			}

			g.Expect(bsvolume).NotTo(BeNil())
			g.Expect(bsvolume.Ephemeral).To(BeNil())
			g.Expect(bsvolume.PersistentVolumeClaim).NotTo(BeNil())

		}, 10*time.Second, time.Second).Should(Succeed())

		deleteNamespace(ctx, ns)
	})

	It("replaces .npmrc", func() {

		// This test relies on the fact that RHDH default config contains secret-files.yaml for .nmrc with:
		//  name: dynamic-plugins-npmrc
		//  annotations:
		//    rhdh.redhat.com/mount-path: /opt/app-root/src/.npmrc.dynamic-plugins
		//    rhdh.redhat.com/containers: install-dynamic-plugins
		// and check if it replaced with one defined in spec.deployment

		if !isProfile("rhdh") {
			Skip("Skipped for non rhdh config")
		}

		ctx := context.Background()
		ns := createNamespace(ctx)
		npmrcSecret := generateSecret(
			ctx, k8sClient, "my-dynamic-plugins-npmrc", ns, map[string]string{".npmrc": "new-npmrc"}, nil, nil,
		)

		bsSpec := api.BackstageSpec{
			Application: &api.Application{
				ExtraFiles: &api.ExtraFiles{
					Secrets: []api.FileObjectRef{
						{
							Name:      npmrcSecret,
							MountPath: "/opt/app-root/src/.npmrc.dynamic-plugins",
							Containers: []string{
								"install-dynamic-plugins",
							},
						},
					},
				},
			},
		}

		backstageName := createAndReconcileBackstage(ctx, ns, bsSpec, "")

		Eventually(func(g Gomega) {
			By("getting the Deployment ")
			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).To(Not(HaveOccurred()))

			// The intelligent-assistant flavour no longer adds an init container
			// (RAG init container was replaced with OKP deployment)
			g.Expect(deploy.PodSpec().InitContainers).To(HaveLen(1))

			initCont := deploy.PodSpec().InitContainers[0]
			g.Expect(initCont.Name).To(Equal("install-dynamic-plugins"))
			found := 0
			for i := range initCont.VolumeMounts {
				if initCont.VolumeMounts[i].MountPath == "/opt/app-root/src/.npmrc.dynamic-plugins" {
					g.Expect(initCont.VolumeMounts[i].Name).To(Equal(npmrcSecret))
					found++
				}
			}
			g.Expect(found).To(Equal(1))

		}, 10*time.Second, time.Second).Should(Succeed())

		deleteNamespace(ctx, ns)
	})

	It("creates rhdh with default Intelligent Assistant flavour", func() {

		if !isProfile("rhdh") {
			Skip("Skipped for non rhdh config")
		}

		ctx := context.Background()
		ns := createNamespace(ctx)
		backstageName := createAndReconcileBackstage(ctx, ns, api.BackstageSpec{}, "")

		Eventually(func(g Gomega) {
			cmList := &corev1.ConfigMapList{}
			err := k8sClient.List(ctx, cmList, client.InNamespace(ns))
			g.Expect(err).ShouldNot(HaveOccurred())

			// check if contains ConfigMaps with "flavour-intelligent-assistant" source
			foundSource := false
			foundOkpConfig := false
			for _, cm := range cmList.Items {
				if cm.Annotations[model.SourceAnnotation] == "flavour-intelligent-assistant" {
					foundSource = true
				}
				if strings.Contains(cm.Data["lightspeed-stack.yaml"], "\nrag:\n  okp:") {
					foundOkpConfig = true
				}
			}
			g.Expect(foundSource).To(BeTrue())
			g.Expect(foundOkpConfig).To(BeFalse())

			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).To(Not(HaveOccurred()))

			foundLightspeedCore := false
			for _, c := range deploy.PodSpec().Containers {
				if c.Name == "lightspeed-core" {
					foundLightspeedCore = true
					g.Expect(c.Args).To(Equal([]string{
						"--synthesized-config-output",
						"/tmp/.generated/run.yaml",
					}))
					for _, env := range c.Env {
						g.Expect(env.Name).NotTo(Equal("OKP_SERVICE_URL"))
					}
				}
			}
			g.Expect(foundLightspeedCore).To(BeTrue())

			okpDeploy := &appsv1.Deployment{}
			err = k8sClient.Get(ctx, types.NamespacedName{
				Namespace: ns,
				Name:      "ia-okp-" + backstageName,
			}, okpDeploy)
			g.Expect(client.IgnoreNotFound(err)).ShouldNot(HaveOccurred())
			g.Expect(err).To(HaveOccurred())

		}, 20*time.Second, time.Second).Should(Succeed())

		deleteNamespace(ctx, ns)
	})

	It("creates default Intelligent Assistant with the explicitly enabled OKP add-on flavour", func() {

		if !isProfile("rhdh") {
			Skip("Skipped for non rhdh config")
		}

		ctx := context.Background()
		ns := createNamespace(ctx)
		backstageName := createAndReconcileBackstage(ctx, ns, api.BackstageSpec{
			Flavours: &[]api.Flavour{
				{Name: "intelligent-assistant-okp", Enabled: true},
			},
		}, "")

		Eventually(func(g Gomega) {
			cmList := &corev1.ConfigMapList{}
			err := k8sClient.List(ctx, cmList, client.InNamespace(ns))
			g.Expect(err).ShouldNot(HaveOccurred())

			foundIaConfig := false
			foundOkpConfig := false
			for _, cm := range cmList.Items {
				if cm.Annotations[model.SourceAnnotation] == "flavour-intelligent-assistant" {
					foundIaConfig = true
				}
				if strings.Contains(cm.Data["lightspeed-stack.yaml"], "\nrag:\n  okp:") {
					foundOkpConfig = true
				}
			}
			g.Expect(foundIaConfig).To(BeTrue())
			g.Expect(foundOkpConfig).To(BeTrue())

			okpDeploy := &appsv1.Deployment{}
			err = k8sClient.Get(ctx, types.NamespacedName{
				Namespace: ns,
				Name:      "ia-okp-" + backstageName,
			}, okpDeploy)
			g.Expect(err).ShouldNot(HaveOccurred())

			okpService := &corev1.Service{}
			err = k8sClient.Get(ctx, types.NamespacedName{
				Namespace: ns,
				Name:      "ia-okp-" + backstageName,
			}, okpService)
			g.Expect(err).ShouldNot(HaveOccurred())

			npList := &networkingv1.NetworkPolicyList{}
			err = k8sClient.List(ctx, npList, client.InNamespace(ns))
			g.Expect(err).ShouldNot(HaveOccurred())
			foundOkpNetworkPolicy := false
			for _, np := range npList.Items {
				if np.Annotations[model.ConfiguredNameAnnotation] == "allow-okp-egress" {
					foundOkpNetworkPolicy = true
				}
			}
			g.Expect(foundOkpNetworkPolicy).To(BeTrue())

			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).ShouldNot(HaveOccurred())
			stackVolumeName := ""
			for _, c := range deploy.PodSpec().Containers {
				if c.Name == "lightspeed-core" {
					g.Expect(c.Args).To(Equal([]string{
						"--synthesized-config-output",
						"/tmp/.generated/run.yaml",
					}))
					for _, mount := range c.VolumeMounts {
						g.Expect(mount.MountPath).NotTo(Equal("/app-root/lightspeed-stack-okp.yaml"))
						if mount.MountPath == "/app-root/lightspeed-stack.yaml" {
							stackVolumeName = mount.Name
							g.Expect(mount.SubPath).To(Equal("lightspeed-stack.yaml"))
						}
					}
					for _, env := range c.Env {
						g.Expect(env.Name).NotTo(Equal("OKP_SERVICE_URL"))
					}
				}
			}
			g.Expect(stackVolumeName).NotTo(BeEmpty())
			foundOkpStackVolume := false
			for _, volume := range deploy.PodSpec().Volumes {
				if volume.Name == stackVolumeName {
					g.Expect(volume.ConfigMap).NotTo(BeNil())
					g.Expect(volume.ConfigMap.Name).To(ContainSubstring("lightspeed-stack-okp-config"))
					foundOkpStackVolume = true
				}
			}
			g.Expect(foundOkpStackVolume).To(BeTrue())

		}, 20*time.Second, time.Second).Should(Succeed())

		deleteNamespace(ctx, ns)
	})

	It("applies the OKP add-on after Intelligent Assistant regardless of flavour declaration order", func() {

		if !isProfile("rhdh") {
			Skip("Skipped for non rhdh config")
		}

		ctx := context.Background()
		ns := createNamespace(ctx)
		backstageName := createAndReconcileBackstage(ctx, ns, api.BackstageSpec{
			Flavours: &[]api.Flavour{
				{Name: "intelligent-assistant-okp", Enabled: true},
				{Name: "intelligent-assistant", Enabled: true},
			},
		}, "")

		Eventually(func(g Gomega) {
			okpDeploy := &appsv1.Deployment{}
			err := k8sClient.Get(ctx, types.NamespacedName{
				Namespace: ns,
				Name:      "ia-okp-" + backstageName,
			}, okpDeploy)
			g.Expect(err).ShouldNot(HaveOccurred())

			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).ShouldNot(HaveOccurred())

			foundLightspeedCore := false
			for _, container := range deploy.PodSpec().Containers {
				if container.Name == "lightspeed-core" {
					foundLightspeedCore = true
					g.Expect(container.Args).To(Equal([]string{
						"--synthesized-config-output",
						"/tmp/.generated/run.yaml",
					}))
				}
			}
			g.Expect(foundLightspeedCore).To(BeTrue())
		}, 20*time.Second, time.Second).Should(Succeed())

		deleteNamespace(ctx, ns)
	})

	It("creates rhdh with no flavours", func() {

		if !isProfile("rhdh") {
			Skip("Skipped for non rhdh config")
		}

		ctx := context.Background()
		ns := createNamespace(ctx)
		backstageName := createAndReconcileBackstage(ctx, ns, api.BackstageSpec{
			Flavours: &[]api.Flavour{},
		}, "")

		Eventually(func(g Gomega) {
			cmList := &corev1.ConfigMapList{}
			err := k8sClient.List(ctx, cmList, client.InNamespace(ns))
			g.Expect(err).ShouldNot(HaveOccurred())

			// check if contains ConfigMaps with "flavour-intelligent-assistant" source
			foundSource := false
			for _, cm := range cmList.Items {
				if cm.Annotations[model.SourceAnnotation] == "flavour-intelligent-assistant" {
					foundSource = true
				}
			}
			g.Expect(foundSource).To(BeFalse())

			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).To(Not(HaveOccurred()))

			foundLightspeedCore := false
			for _, c := range deploy.PodSpec().Containers {
				if c.Name == "lightspeed-core" {
					foundLightspeedCore = true
				}
			}
			g.Expect(foundLightspeedCore).To(BeFalse())

			foundInitRagData := false
			for _, c := range deploy.PodSpec().InitContainers {
				if c.Name == "init-rag-data" {
					foundInitRagData = true
				}
			}
			g.Expect(foundInitRagData).To(BeFalse())

		}, 20*time.Second, time.Second).Should(Succeed())

		deleteNamespace(ctx, ns)
	})

	It("creates Backstage with inline dynamic plugins", func() {
		if !isProfile("rhdh") {
			Skip("Skipped for non rhdh config")
		}

		ctx := context.Background()
		ns := createNamespace(ctx)

		pluginConfigJSON, _ := yaml.YAMLToJSON([]byte(`
app:
  analytics:
    segment:
      writeKey: ${TEST_SEGMENT_KEY}
`))

		bs := api.BackstageSpec{
			Application: &api.Application{
				DynamicPlugins: []v1alpha5.DynamicPluginConfig{
					{
						Package: "ref://backstage-community-plugin-analytics-provider-segment",
						Enabled: ptr.To(true),
						PluginConfig: &apiextensionsv1.JSON{
							Raw: pluginConfigJSON,
						},
					},
					{
						Package: "ref://backstage-plugin-kubernetes",
						Enabled: ptr.To(false),
					},
				},
			},
		}

		backstageName := createAndReconcileBackstage(ctx, ns, bs, "")

		Eventually(func(g Gomega) {
			By("verifying ConfigMap was generated")
			cm := &corev1.ConfigMap{}
			cmName := model.DynamicPluginsDefaultName(backstageName)
			err := k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: cmName}, cm)
			g.Expect(err).ShouldNot(HaveOccurred())

			By("verifying ConfigMap contains our inline plugins")
			if model.IsOperatorDPProcessing() {
				// When OPERATOR_DP_PROCESSING=true, ConfigMap contains packages.txt with enabled plugins only
				packagesData, ok := cm.Data["packages.txt"]
				g.Expect(ok).To(BeTrue())
				g.Expect(packagesData).NotTo(BeEmpty())
				g.Expect(packagesData).To(ContainSubstring("backstage-community-plugin-analytics-provider-segment"))
				// Only enabled plugins in packages.txt, so kubernetes frontend plugin (enabled: false) should NOT be present
				g.Expect(packagesData).NotTo(ContainSubstring("backstage-plugin-kubernetes@"))
			} else {
				// When OPERATOR_DP_PROCESSING=false, ConfigMap contains full dynamic-plugins.yaml
				configData, ok := cm.Data[model.DynamicPluginsFile]
				g.Expect(ok).To(BeTrue())
				g.Expect(configData).NotTo(BeEmpty())
				g.Expect(configData).To(ContainSubstring("backstage-community-plugin-analytics-provider-segment"))
				g.Expect(configData).To(ContainSubstring("backstage-plugin-kubernetes"))
				g.Expect(configData).To(ContainSubstring("TEST_SEGMENT_KEY"))
			}

			By("verifying deployment has correct volume mount")
			deploy, err := backstageDeployment(ctx, k8sClient, ns, backstageName)
			g.Expect(err).ShouldNot(HaveOccurred())

			podSpec := deploy.PodSpec()
			g.Expect(utils.GenerateVolumeNameFromCmOrSecret(cmName)).To(BeAddedAsVolumeToPodSpec(*podSpec))

			// Verify init container has the volume mount
			var initContainer *corev1.Container
			for i := range podSpec.InitContainers {
				if podSpec.InitContainers[i].Name == "install-dynamic-plugins" {
					initContainer = &podSpec.InitContainers[i]
					break
				}
			}
			g.Expect(initContainer).NotTo(BeNil())

			foundMount := false
			for _, vm := range initContainer.VolumeMounts {
				if vm.Name == utils.GenerateVolumeNameFromCmOrSecret(cmName) {
					foundMount = true
					break
				}
			}
			g.Expect(foundMount).To(BeTrue(), "init container should have volume mount for generated ConfigMap")

		}, time.Minute, time.Second).Should(Succeed(), controllerMessage())

		deleteNamespace(ctx, ns)
	})

})
