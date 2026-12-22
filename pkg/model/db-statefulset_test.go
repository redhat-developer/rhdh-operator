package model

import (
	"context"
	"testing"

	"github.com/redhat-developer/rhdh-operator/pkg/platform"

	corev1 "k8s.io/api/core/v1"

	"k8s.io/utils/ptr"

	"github.com/redhat-developer/rhdh-operator/api"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/stretchr/testify/assert"
)

var dbStatefulSetBackstage = &api.Backstage{
	ObjectMeta: metav1.ObjectMeta{
		Name:      "bs",
		Namespace: "ns123",
	},
	Spec: api.BackstageSpec{
		Database:    &api.Database{},
		Application: &api.Application{},
	},
}

// test default StatefulSet
func TestDefault(t *testing.T) {
	bs := *dbStatefulSetBackstage.DeepCopy()
	testObj := createBackstageTest(bs).withDefaultConfig(true)

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)
	assert.NoError(t, err)

	dbService := model.GetRuntimeObject(DbServiceKey).(*DbService)
	dbStatefulSet := model.GetRuntimeObject(DbStatefulSetKey).(*DbStatefulSet)
	assert.Equal(t, dbService.service.Name, dbStatefulSet.statefulSet.Spec.ServiceName)
	assert.Equal(t, corev1.ClusterIPNone, dbService.service.Spec.ClusterIP)
	assert.Equal(
		t, "quay.io/fedora/postgresql-18:latest", dbStatefulSet.statefulSet.Spec.Template.Spec.Containers[0].Image,
	)
}

// It tests the overriding image feature
func TestOverrideDbImage(t *testing.T) {
	bs := *dbStatefulSetBackstage.DeepCopy()

	bs.Spec.Database.EnableLocalDb = ptr.To(false)

	testObj := createBackstageTest(bs).withDefaultConfig(true).
		addToDefaultConfig("db-statefulset.yaml", "rhdh-db-statefulset.yaml").withLocalDb(true)

	t.Setenv(LocalDbImageEnvVar, "dummy")

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)
	assert.NoError(t, err)

	dbStatefulSet := model.GetRuntimeObject(DbStatefulSetKey).(*DbStatefulSet)
	assert.Equal(t, "dummy", dbStatefulSet.statefulSet.Spec.Template.Spec.Containers[0].Image)
}

// test bs.Spec.Application.ImagePullSecrets shared with StatefulSet
// func TestImagePullSecretSpec(t *testing.T) {
//	//bs := *dbStatefulSetBackstage.DeepCopy()
//	//bs.Spec.Application.ImagePullSecrets = []string{"my-secret1", "my-secret2"}
//	//
//	//testObj := createBackstageTest(bs).withDefaultConfig(true)
//	//model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)
//	//assert.NoError(t, err)
//	//
//	//assert.Equal(t, 2, len(model.localDbStatefulSet.statefulSet.Spec.Template.Spec.ImagePullSecrets))
//	//assert.Equal(t, "my-secret1", model.localDbStatefulSet.statefulSet.Spec.Template.Spec.ImagePullSecrets[0].Name)
//	//assert.Equal(t, "my-secret2", model.localDbStatefulSet.statefulSet.Spec.Template.Spec.ImagePullSecrets[1].Name)
//
//	// no image pull secrets specified
//	bs := *dbStatefulSetBackstage.DeepCopy()
//	testObj := createBackstageTest(bs).withDefaultConfig(true).
//		addToDefaultConfig("db-statefulset.yaml", "ips-db-statefulset.yaml")
//
//	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.OpenShift, testObj.scheme)
//	if assert.NoError(t, err) {
//		// if imagepullsecrets not defined - default used
//		assert.Equal(t, 2, len(model.localDbStatefulSet.statefulSet.Spec.Template.Spec.ImagePullSecrets))
//		assert.Equal(t, "ips-db1", model.localDbStatefulSet.statefulSet.Spec.Template.Spec.ImagePullSecrets[0].Name)
//		assert.Equal(t, "ips-db2", model.localDbStatefulSet.statefulSet.Spec.Template.Spec.ImagePullSecrets[1].Name)
//	}
//
//	// empty list of image pull secrets
//	// bs = *dbStatefulSetBackstage.DeepCopy()
//	// bs.Spec.Application.ImagePullSecrets = []string{}
//	//
//	// testObj = createBackstageTest(bs).withDefaultConfig(true).
//	//	addToDefaultConfig("db-statefulset.yaml", "ips-db-statefulset.yaml")
//	//
//	// model, err = InitObjects(context.TODO(), bs, testObj.externalConfig, platform.OpenShift, testObj.scheme)
//	// if assert.NoError(t, err) {
//	//	assert.Equal(t, 0, len(model.localDbStatefulSet.statefulSet.Spec.Template.Spec.ImagePullSecrets))
//	// }
// }
