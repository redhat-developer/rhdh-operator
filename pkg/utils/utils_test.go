package utils

import (
	"os"
	"testing"

	appsv1 "k8s.io/api/apps/v1"

	openshift "github.com/openshift/api/route/v1"

	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
)

var util_test_scheme = runtime.NewScheme()

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(util_test_scheme))
}

func TestToRFC1123Label(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		// The inputs below are all valid names for K8s ConfigMaps or Secrets.

		{
			name: "should replace invalid characters with a dash",
			in:   "kube-root-ca.crt",
			want: "kube-root-ca-crt",
		},
		{
			name: "all-numeric string should remain unchanged",
			in:   "123456789",
			want: "123456789",
		},
		{
			name: "should truncate up to the maximum length and remove leading and trailing dashes",
			in:   "ppxkgq.df-yyatvyrgjtwivunibicne-bvyyotvonbrtfv-awylmrez.ksvqjw-z.xpgdi", /* 70 characters */
			want: "ppxkgq-df-yyatvyrgjtwivunibicne-bvyyotvonbrtfv-awylmrez-ksvqjw",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ToRFC1123Label(tt.in); got != tt.want {
				t.Errorf("ToRFC1123Label() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestReadMultiObject(t *testing.T) {

	y := `
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: pvc1
spec:
  storageClassName: local-storage
  accessModes:
    - ReadWriteOnce
  resources:
    requests:
      storage: 1Gi
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: pvc2
spec:
  storageClassName: local-storage2
  accessModes:
     - ReadWriteOnce
  resources:
     requests:
       storage: 2Gi`

	objects, err := ReadYamls([]byte(y), nil /* &corev1.PersistentVolumeClaim{}, */, *util_test_scheme)

	assert.NoError(t, err)

	assert.Equal(t, 2, len(objects))
	assert.Equal(t, "pvc1", objects[0].GetName())

}

func TestReadMultiInvalidObject(t *testing.T) {

	y := `
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: pvc1
spec:
  storageClassName: local-storage
  accessModes:
    - ReadWriteOnce
  resources:
    requests:
      storage: 1Gi
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: pvc2
data:`

	_, err := ReadYamls([]byte(y), nil /* &corev1.PersistentVolumeClaim{}, */, *util_test_scheme)

	// Kind not match for the second item, PersistentVolumeClaim expected
	// TODO with unstructured change we do not have this error anymore as we do not have expected kind.
	//   Should we test it in another way/place?
	// assert.EqualError(t, err, "GroupVersionKind not match, found: /v1, Kind=ConfigMap,
	// expected: [/v1, Kind=PersistentVolumeClaim]")
	assert.NoError(t, err)
}

func TestPlatformPatchMerge(t *testing.T) {

	// ocp (no patch, so default)
	conf, err := os.ReadFile("testdata/deployment.yaml")
	assert.NoError(t, err)

	// Read platform patch
	pp, err := ReadPlatformPatch("testdata/deployment.yaml", "ocp")
	assert.NoError(t, err)

	obj, err := ReadYamls(conf, pp, *util_test_scheme)
	assert.NoError(t, err)

	depl, ok := obj[0].(*appsv1.Deployment)
	assert.Equal(t, true, ok)
	assert.Equal(t, int32(1), *depl.Spec.Replicas)
	assert.Nil(t, depl.Spec.Template.Spec.SecurityContext)

	// k8s (patched)
	pp, err = ReadPlatformPatch("testdata/deployment.yaml", "k8s")
	assert.NoError(t, err)

	obj, err = ReadYamls(conf, pp, *util_test_scheme)
	assert.NoError(t, err)

	depl, ok = obj[0].(*appsv1.Deployment)
	assert.Equal(t, true, ok)
	assert.Equal(t, int32(2), *depl.Spec.Replicas)
	assert.NotNil(t, *depl.Spec.Template.Spec.SecurityContext)
	assert.Equal(t, int64(1001), *depl.Spec.Template.Spec.SecurityContext.FSGroup)

}

func TestGetObjectKind(t *testing.T) {

	objk := GetObjectKind(&corev1.PersistentVolumeClaim{}, util_test_scheme)
	assert.NotNil(t, objk)
	assert.Equal(t, "PersistentVolumeClaim", objk.Kind)
	assert.Equal(t, "v1", objk.Version)

	// should fail since openshift scheme is not registered for this test
	objk = GetObjectKind(&openshift.Route{}, util_test_scheme)
	assert.Nil(t, objk)

}

func TestBoolEnvVar(t *testing.T) {

	// not defined - true
	assert.True(t, BoolEnvVar("MyVar", true))
	// false
	t.Setenv("MyVar", "false")
	assert.False(t, BoolEnvVar("MyVar", true))
	// anything else than eligible to false - true
	t.Setenv("MyVar", "anything")
	assert.True(t, BoolEnvVar("anything", true))
}

func TestCommaSeparated(t *testing.T) {
	assert.Equal(t, []string{}, ParseCommaSeparated(""))
	assert.Equal(t, []string{"value1"}, ParseCommaSeparated("value1"))
	assert.Equal(t, []string{"value1", "value2", "value3"}, ParseCommaSeparated("value1,value2,value3"))
	assert.Equal(t, []string{"value1", "value2", "value3"}, ParseCommaSeparated("value1, value2, value3"))
	assert.Equal(t, []string{"value1", "value2"}, ParseCommaSeparated(",value1,value2,"))
}

func TestHasSchemePrefix(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		scheme   string
		expected bool
	}{
		// Case-insensitive URI schemes (RFC 3986)
		{"oci lowercase", "oci://registry/image", "oci://", true},
		{"oci uppercase", "OCI://registry/image", "oci://", true},
		{"oci mixed case", "Oci://registry/image", "oci://", true},
		{"https lowercase", "https://example.com", "https://", true},
		{"https uppercase", "HTTPS://example.com", "https://", true},
		{"https mixed case", "Https://example.com", "https://", true},
		{"http lowercase", "http://example.com", "http://", true},
		{"http uppercase", "HTTP://example.com", "http://", true},
		{"file lowercase", "file:/path/to/file", "file:", true},
		{"file uppercase", "FILE:/path/to/file", "file:", true},
		{"file mixed case", "File:/path/to/file", "file:", true},

		// No match cases
		{"wrong scheme", "oci://registry/image", "https://", false},
		{"too short", "oci", "oci://", false},
		{"empty url", "", "oci://", false},
		{"partial match", "oci:/registry", "oci://", false},

		// Local path prefix (not a URI scheme, but included for completeness)
		{"local path", "./path/to/file", "./", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := HasSchemePrefix(tt.url, tt.scheme)
			assert.Equal(t, tt.expected, result, "HasSchemePrefix(%q, %q) = %v, want %v", tt.url, tt.scheme, result, tt.expected)
		})
	}
}
