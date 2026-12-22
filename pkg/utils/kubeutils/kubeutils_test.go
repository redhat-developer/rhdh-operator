package kubeutils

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

	"github.com/redhat-developer/rhdh-operator/pkg/utils"
)

var util_test_scheme = runtime.NewScheme()

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(util_test_scheme))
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
	pp, err := utils.ReadPlatformPatch("testdata/deployment.yaml", "ocp")
	assert.NoError(t, err)

	obj, err := ReadYamls(conf, pp, *util_test_scheme)
	assert.NoError(t, err)

	depl, ok := obj[0].(*appsv1.Deployment)
	assert.Equal(t, true, ok)
	assert.Equal(t, int32(1), *depl.Spec.Replicas)
	assert.Nil(t, depl.Spec.Template.Spec.SecurityContext)

	// k8s (patched)
	pp, err = utils.ReadPlatformPatch("testdata/deployment.yaml", "k8s")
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
