package controller

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/redhat-developer/rhdh-operator/api"
	"github.com/redhat-developer/rhdh-operator/pkg/catalog"
	"github.com/redhat-developer/rhdh-operator/pkg/model"
)

func setupCatalogTestReconciler(objects ...client.Object) *DevHubPluginCatalogReconciler {
	scheme := runtime.NewScheme()
	_ = api.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objects...).
		Build()

	return &DevHubPluginCatalogReconciler{
		Client:            fakeClient,
		Scheme:            scheme,
		OperatorNamespace: "rhdh-operator",
		Processor:         catalog.NewProcessor(),
	}
}

// listAndBuildInputs is a test helper that lists catalogs and builds inputs
func listAndBuildInputs(r *DevHubPluginCatalogReconciler, ctx context.Context) ([]catalog.CatalogInput, error) {
	catalogList := &api.DevHubPluginCatalogList{}
	if err := r.List(ctx, catalogList); err != nil {
		return nil, err
	}
	var inputs []catalog.CatalogInput
	for i := range catalogList.Items {
		input, err := r.buildCatalogInput(ctx, &catalogList.Items[i], nil)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, input)
	}
	return inputs, nil
}

func TestBuildCatalogInput_NoCatalogs(t *testing.T) {
	r := setupCatalogTestReconciler()

	inputs, err := listAndBuildInputs(r, context.TODO())
	require.NoError(t, err)
	assert.Empty(t, inputs)
}

func TestBuildCatalogInput_SingleCatalog(t *testing.T) {
	dhpc := &api.DevHubPluginCatalog{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-catalog",
		},
		Spec: api.DevHubPluginCatalogSpec{
			Source: api.CatalogSource{
				Ref: "oci://registry.example.com/rhdh/plugin-catalog:v1",
			},
		},
	}

	r := setupCatalogTestReconciler(dhpc)

	inputs, err := listAndBuildInputs(r, context.TODO())
	require.NoError(t, err)
	require.Len(t, inputs, 1)
	assert.Equal(t, "oci://registry.example.com/rhdh/plugin-catalog:v1", inputs[0].Ref)
	assert.False(t, inputs[0].SkipTLSVerify)
	assert.Nil(t, inputs[0].DockerConfig)
	assert.Nil(t, inputs[0].CACert)
}

func TestBuildCatalogInput_WithSkipTLSVerify(t *testing.T) {
	dhpc := &api.DevHubPluginCatalog{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-catalog",
		},
		Spec: api.DevHubPluginCatalogSpec{
			Source: api.CatalogSource{
				Ref:           "oci://registry.example.com/rhdh/plugin-catalog:v1",
				SkipTLSVerify: true,
			},
		},
	}

	r := setupCatalogTestReconciler(dhpc)

	inputs, err := listAndBuildInputs(r, context.TODO())
	require.NoError(t, err)
	require.Len(t, inputs, 1)
	assert.True(t, inputs[0].SkipTLSVerify)
}

func TestBuildCatalogInput_WithPullSecret(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "registry-creds",
			Namespace: "rhdh-operator",
		},
		Data: map[string][]byte{
			".dockerconfigjson": []byte(`{"auths":{"registry.example.com":{"auth":"dXNlcjpwYXNz"}}}`),
		},
	}

	dhpc := &api.DevHubPluginCatalog{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-catalog",
		},
		Spec: api.DevHubPluginCatalogSpec{
			Source: api.CatalogSource{
				Ref: "oci://registry.example.com/rhdh/plugin-catalog:v1",
				PullSecret: &corev1.LocalObjectReference{
					Name: "registry-creds",
				},
			},
		},
	}

	r := setupCatalogTestReconciler(dhpc, secret)

	inputs, err := listAndBuildInputs(r, context.TODO())
	require.NoError(t, err)
	require.Len(t, inputs, 1)
	assert.NotNil(t, inputs[0].DockerConfig)
	assert.Contains(t, string(inputs[0].DockerConfig), "registry.example.com")
}

func TestBuildCatalogInput_WithCACert(t *testing.T) {
	caCert := `-----BEGIN CERTIFICATE-----
MIIBkTCB+wIJAKHBfpegPjMCMA0GCSqGSIb3DQEBCwUAMBExDzANBgNVBAMMBnRl
-----END CERTIFICATE-----`

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "registry-ca",
			Namespace: "rhdh-operator",
		},
		Data: map[string]string{
			"ca.crt": caCert,
		},
	}

	dhpc := &api.DevHubPluginCatalog{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-catalog",
		},
		Spec: api.DevHubPluginCatalogSpec{
			Source: api.CatalogSource{
				Ref: "oci://registry.example.com/rhdh/plugin-catalog:v1",
				CertificateAuthority: &corev1.ConfigMapKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{
						Name: "registry-ca",
					},
					Key: "ca.crt",
				},
			},
		},
	}

	r := setupCatalogTestReconciler(dhpc, cm)

	inputs, err := listAndBuildInputs(r, context.TODO())
	require.NoError(t, err)
	require.Len(t, inputs, 1)
	assert.NotNil(t, inputs[0].CACert)
	assert.Contains(t, string(inputs[0].CACert), "BEGIN CERTIFICATE")
}

func TestBuildCatalogInput_WithCACert_DefaultKey(t *testing.T) {
	caCert := `-----BEGIN CERTIFICATE-----
MIIBkTCB+wIJAKHBfpegPjMCMA0GCSqGSIb3DQEBCwUAMBExDzANBgNVBAMMBnRl
-----END CERTIFICATE-----`

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "registry-ca",
			Namespace: "rhdh-operator",
		},
		Data: map[string]string{
			"ca.crt": caCert,
		},
	}

	dhpc := &api.DevHubPluginCatalog{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-catalog",
		},
		Spec: api.DevHubPluginCatalogSpec{
			Source: api.CatalogSource{
				Ref: "oci://registry.example.com/rhdh/plugin-catalog:v1",
				CertificateAuthority: &corev1.ConfigMapKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{
						Name: "registry-ca",
					},
					// Key is empty - should default to "ca.crt"
				},
			},
		},
	}

	r := setupCatalogTestReconciler(dhpc, cm)

	inputs, err := listAndBuildInputs(r, context.TODO())
	require.NoError(t, err)
	require.Len(t, inputs, 1)
	assert.NotNil(t, inputs[0].CACert)
}

func TestBuildCatalogInput_MultipleCatalogs(t *testing.T) {
	dhpc1 := &api.DevHubPluginCatalog{
		ObjectMeta: metav1.ObjectMeta{
			Name: "catalog-1",
		},
		Spec: api.DevHubPluginCatalogSpec{
			Source: api.CatalogSource{
				Ref: "oci://registry.example.com/rhdh/plugin-catalog-1:v1",
			},
		},
	}

	dhpc2 := &api.DevHubPluginCatalog{
		ObjectMeta: metav1.ObjectMeta{
			Name: "catalog-2",
		},
		Spec: api.DevHubPluginCatalogSpec{
			Source: api.CatalogSource{
				Ref: "oci://registry.example.com/rhdh/plugin-catalog-2:v1",
			},
		},
	}

	r := setupCatalogTestReconciler(dhpc1, dhpc2)

	inputs, err := listAndBuildInputs(r, context.TODO())
	require.NoError(t, err)
	assert.Len(t, inputs, 2)
}

func TestBuildCatalogInput_MissingSecret_Fails(t *testing.T) {
	dhpc := &api.DevHubPluginCatalog{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-catalog",
		},
		Spec: api.DevHubPluginCatalogSpec{
			Source: api.CatalogSource{
				Ref: "oci://registry.example.com/rhdh/plugin-catalog:v1",
				PullSecret: &corev1.LocalObjectReference{
					Name: "non-existent-secret",
				},
			},
		},
	}

	r := setupCatalogTestReconciler(dhpc)

	_, err := listAndBuildInputs(r, context.TODO())
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get pull secret")
	assert.Contains(t, err.Error(), "non-existent-secret")
}

func TestBuildCatalogInput_MissingCACert_Fails(t *testing.T) {
	dhpc := &api.DevHubPluginCatalog{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-catalog",
		},
		Spec: api.DevHubPluginCatalogSpec{
			Source: api.CatalogSource{
				Ref: "oci://registry.example.com/rhdh/plugin-catalog:v1",
				CertificateAuthority: &corev1.ConfigMapKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{
						Name: "non-existent-ca",
					},
				},
			},
		},
	}

	r := setupCatalogTestReconciler(dhpc)

	_, err := listAndBuildInputs(r, context.TODO())
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get CA ConfigMap")
	assert.Contains(t, err.Error(), "non-existent-ca")
}

func TestApplyConfigMap_WithPlugins(t *testing.T) {
	// Simulate default-config ConfigMap with existing dynamic-plugins.yaml
	existingCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      DefaultConfigMapName,
			Namespace: "rhdh-operator",
		},
		Data: map[string]string{
			"app-config.yaml": "app:\n  title: My Backstage\n",
			"dynamic-plugins.yaml": `plugins:
  - package: "oci://old-registry.com/old-plugin:1.0"
    disabled: false
`,
		},
	}

	r := setupCatalogTestReconciler(existingCM)

	// Create plugins map
	plugins := make(catalog.PluginMap)
	plugins["plugin-techdocs"] = model.DynaPlugin{
		Package: "oci://registry.example.com/rhdh/plugin-techdocs:1.0",
		Enabled: ptr.To(true),
	}
	plugins["plugin-kubernetes"] = model.DynaPlugin{
		Package: "oci://registry.example.com/rhdh/plugin-kubernetes:2.0",
		Enabled: ptr.To(true),
	}

	err := r.applyConfigMap(context.TODO(), plugins)
	require.NoError(t, err)

	// Verify the ConfigMap was patched
	cm := &corev1.ConfigMap{}
	err = r.Get(context.TODO(), types.NamespacedName{
		Name:      DefaultConfigMapName,
		Namespace: "rhdh-operator",
	}, cm)
	require.NoError(t, err)

	// Verify dynamic-plugins.yaml was replaced
	assert.Contains(t, cm.Data, "dynamic-plugins.yaml")
	dpContent := cm.Data["dynamic-plugins.yaml"]
	assert.Contains(t, dpContent, "enabled: true")
	assert.NotContains(t, dpContent, "disabled:")

	// Content should be a ConfigMap YAML
	var configMap map[string]interface{}
	err = yaml.Unmarshal([]byte(dpContent), &configMap)
	require.NoError(t, err, "dynamic-plugins.yaml should be a ConfigMap YAML")
	assert.Equal(t, "v1", configMap["apiVersion"])
	assert.Equal(t, "ConfigMap", configMap["kind"])

	// Verify other keys are preserved
	assert.Equal(t, "app:\n  title: My Backstage\n", cm.Data["app-config.yaml"])
}

func TestApplyConfigMap_EmptyPlugins(t *testing.T) {
	// Simulate default-config ConfigMap WITHOUT dynamic-plugins.yaml
	existingCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      DefaultConfigMapName,
			Namespace: "rhdh-operator",
		},
		Data: map[string]string{
			"app-config.yaml": "app:\n  title: My Backstage\n",
		},
	}

	r := setupCatalogTestReconciler(existingCM)

	// Empty plugins map
	plugins := make(catalog.PluginMap)

	err := r.applyConfigMap(context.TODO(), plugins)
	require.NoError(t, err)

	// Verify the ConfigMap was patched
	cm := &corev1.ConfigMap{}
	err = r.Get(context.TODO(), types.NamespacedName{
		Name:      DefaultConfigMapName,
		Namespace: "rhdh-operator",
	}, cm)
	require.NoError(t, err)

	// Verify dynamic-plugins.yaml was created with empty plugins
	assert.Contains(t, cm.Data, "dynamic-plugins.yaml")

	// Verify other keys are preserved
	assert.Equal(t, "app:\n  title: My Backstage\n", cm.Data["app-config.yaml"])
}

func TestConstants(t *testing.T) {
	assert.Equal(t, "rhdh-default-config", DefaultConfigMapName)
}

// The catalog index must be rewritten through the same plugin-registry-mirror config
// the dynamic plugins use, otherwise a disconnected cluster still reaches out to the
// upstream registry for it.
func TestBuildCatalogInput_AppliesRegistryMirror(t *testing.T) {
	mirrors := &model.ImageDigestMirrors{
		ImageMirrors: []model.ImageDigestMirror{
			{Source: "quay.io", Mirrors: []string{"mirror.example.com/quay"}},
			{Source: "quay.io/rhdh", Mirrors: []string{"mirror.example.com/rhdh"}},
		},
	}

	for _, tt := range []struct {
		name     string
		ref      string
		mirrors  *model.ImageDigestMirrors
		expected string
	}{
		{
			name:     "most specific source wins",
			ref:      "oci://quay.io/rhdh/plugin-catalog-index:2.2",
			mirrors:  mirrors,
			expected: "oci://mirror.example.com/rhdh/plugin-catalog-index:2.2",
		},
		{
			name:     "unmatched registry is left alone",
			ref:      "oci://ghcr.io/other/catalog:1.0",
			mirrors:  mirrors,
			expected: "oci://ghcr.io/other/catalog:1.0",
		},
		{
			name:     "no mirror config configured",
			ref:      "oci://quay.io/rhdh/plugin-catalog-index:2.2",
			mirrors:  nil,
			expected: "oci://quay.io/rhdh/plugin-catalog-index:2.2",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dhpc := &api.DevHubPluginCatalog{
				ObjectMeta: metav1.ObjectMeta{Name: "c", Namespace: "rhdh-operator"},
				Spec:       api.DevHubPluginCatalogSpec{Source: api.CatalogSource{Ref: tt.ref}},
			}
			r := setupCatalogTestReconciler(dhpc)

			input, err := r.buildCatalogInput(context.TODO(), dhpc, tt.mirrors)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, input.Ref)
		})
	}
}

// A DevHubPluginCatalog outside the operator namespace must not drive a reconcile.
// Such a CR is tenant-creatable via OLM role aggregation, and processing reaches an
// OCI fetch that uses an operator-namespace pull secret against a CR-supplied registry.
func TestCatalogReconcile_IgnoresOutOfNamespaceRequest(t *testing.T) {
	// This catalog lives in the operator namespace and fails fast once processed:
	// its pull secret does not exist. That makes "did we process?" observable
	// without any network access.
	dhpc := &api.DevHubPluginCatalog{
		ObjectMeta: metav1.ObjectMeta{Name: "operator-catalog", Namespace: "rhdh-operator"},
		Spec: api.DevHubPluginCatalogSpec{
			Source: api.CatalogSource{
				Ref:        "oci://registry.example.com/rhdh/plugin-catalog:v1",
				PullSecret: &corev1.LocalObjectReference{Name: "missing-secret"},
			},
		},
	}
	r := setupCatalogTestReconciler(dhpc)

	res, err := r.Reconcile(context.TODO(), ctrl.Request{
		NamespacedName: types.NamespacedName{Namespace: "tenant-ns", Name: "tenant-catalog"},
	})
	require.NoError(t, err, "a tenant-namespace trigger must be ignored, not processed")
	assert.Equal(t, ctrl.Result{}, res)

	// Non-vacuity: the identical reconcile from the operator namespace does reach
	// processing, so the assertion above is about the namespace and nothing else.
	_, err = r.Reconcile(context.TODO(), ctrl.Request{
		NamespacedName: types.NamespacedName{Namespace: "rhdh-operator", Name: "operator-catalog"},
	})
	require.Error(t, err, "an operator-namespace trigger should reach catalog processing")
	assert.Contains(t, err.Error(), "pull secret")
}
