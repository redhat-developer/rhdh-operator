package model

import (
	"context"
	"testing"

	"github.com/redhat-developer/rhdh-operator/pkg/model/multiobject"
	"github.com/redhat-developer/rhdh-operator/pkg/platform"

	"k8s.io/utils/ptr"

	"github.com/redhat-developer/rhdh-operator/pkg/utils"

	"github.com/redhat-developer/rhdh-operator/api"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/stretchr/testify/assert"
)

var (
	secretFilesTestBackstage = api.Backstage{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "bs",
			Namespace: "ns123",
		},
		Spec: api.BackstageSpec{
			Application: &api.Application{
				ExtraFiles: &api.ExtraFiles{
					MountPath: "/my/path",
					Secrets:   []api.FileObjectRef{},
				},
			},
		},
	}
)

func TestDefaultSecretFiles(t *testing.T) {

	bs := *secretFilesTestBackstage.DeepCopy()

	testObj := createBackstageTest(bs).withDefaultConfig(true).addToDefaultConfig(SecretFilesKey, "raw-secret-files.yaml")

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)

	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)

	assert.Equal(t, 1, len(deployment.container().VolumeMounts))
	assert.Equal(t, 1, len(deployment.podSpec().Volumes))

}

func TestDefaultMultiSecretFiles(t *testing.T) {

	bs := api.Backstage{
		ObjectMeta: metav1.ObjectMeta{
			Name: "bs",
		},
		Spec: api.BackstageSpec{
			Database: &api.Database{
				EnableLocalDb: ptr.To(false),
			},
		},
	}

	testObj := createBackstageTest(bs).withDefaultConfig(true).
		addToDefaultConfig("deployment.yaml", "multicontainer-deployment.yaml").
		addToDefaultConfig(SecretFilesKey, "raw-multi-secret.yaml")

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	secretFiles := model.GetRuntimeObject(SecretFilesKey)
	assert.NotNil(t, secretFiles)
	obj := secretFiles.Object()
	mo := obj.(*multiobject.MultiObject)
	assert.Equal(t, 3, len(mo.Items))
	// data1+data2,data3+data4,data5
	assert.Equal(t, 3, len(model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).container().VolumeMounts))
	// data1+data2,data5
	assert.Equal(
		t,
		2,
		len(
			model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).containerByName("install-dynamic-plugins").VolumeMounts,
		),
	)
	// data5
	assert.Equal(
		t, 1,
		len(model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).containerByName("another-container").VolumeMounts),
	)
	assert.Equal(t, 3, len(model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).podSpec().Volumes))
}

func TestSpecifiedSecretFiles(t *testing.T) {

	bs := *secretFilesTestBackstage.DeepCopy()
	sf := &bs.Spec.Application.ExtraFiles.Secrets
	// 0 - expected subPath="conf.yaml", expected defaultMountPath=/
	*sf = append(*sf, api.FileObjectRef{Name: "secret1", Key: "conf.yaml"})
	*sf = append(*sf, api.FileObjectRef{Name: "secret2", MountPath: "/custom/path"})
	// https://issues.redhat.com/browse/RHIDP-2246 - mounting secret/CM with dot in the name
	*sf = append(*sf, api.FileObjectRef{Name: "secret.dot", Key: "conf3.yaml"})

	testObj := createBackstageTest(bs).withDefaultConfig(true)

	testObj.externalConfig.ExtraFileSecretKeys = map[string]DataObjectKeys{}
	testObj.externalConfig.ExtraFileSecretKeys["secret1"] = NewDataObjectKeys(nil, nil)
	testObj.externalConfig.ExtraFileSecretKeys["secret2"] = NewDataObjectKeys(map[string]string{"conf.yaml": "data"}, nil)
	testObj.externalConfig.ExtraFileSecretKeys["secret.dot"] = NewDataObjectKeys(
		nil, map[string][]byte{"conf3.yaml": []byte("data")},
	)

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.True(t, len(model.GetRuntimeObjects()) > 0)

	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)

	assert.Equal(t, 3, len(deployment.container().VolumeMounts))
	assert.Equal(t, 0, len(deployment.container().Args))
	assert.Equal(t, 3, len(deployment.podSpec().Volumes))

	assert.Equal(t, utils.GenerateVolumeNameFromCmOrSecret("secret1"), deployment.podSpec().Volumes[0].Name)
	assert.Equal(t, utils.GenerateVolumeNameFromCmOrSecret("secret2"), deployment.podSpec().Volumes[1].Name)
	assert.Equal(t, utils.GenerateVolumeNameFromCmOrSecret("secret.dot"), deployment.podSpec().Volumes[2].Name)

	assert.Equal(t, utils.GenerateVolumeNameFromCmOrSecret("secret1"), deployment.container().VolumeMounts[0].Name)
	assert.Equal(t, utils.GenerateVolumeNameFromCmOrSecret("secret2"), deployment.container().VolumeMounts[1].Name)
	assert.Equal(t, utils.GenerateVolumeNameFromCmOrSecret("secret.dot"), deployment.container().VolumeMounts[2].Name)

	assert.Equal(t, "/my/path/conf.yaml", deployment.container().VolumeMounts[0].MountPath)
	assert.Equal(t, "/custom/path", deployment.container().VolumeMounts[1].MountPath)

	assert.Equal(t, "conf.yaml", deployment.container().VolumeMounts[0].SubPath)
	assert.Equal(t, "", deployment.container().VolumeMounts[1].SubPath)

}

func TestFailedValidation(t *testing.T) {
	bs := *secretFilesTestBackstage.DeepCopy()
	sf := &bs.Spec.Application.ExtraFiles.Secrets
	*sf = append(*sf, api.FileObjectRef{Name: "secret1"})

	testObj := createBackstageTest(bs).withDefaultConfig(true)
	_, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)
	assert.ErrorContains(t, err, "key or mountPath has to be specified for secret secret1")

}

func TestDefaultAndSpecifiedSecretFiles(t *testing.T) {

	bs := *secretFilesTestBackstage.DeepCopy()
	sf := &bs.Spec.Application.ExtraFiles.Secrets
	*sf = append(*sf, api.FileObjectRef{Name: "secret1", Key: "conf.yaml"})
	testObj := createBackstageTest(bs).withDefaultConfig(true).
		addToDefaultConfig("secret-files.yaml", "raw-secret-files.yaml")

	testObj.externalConfig.ExtraFileSecretKeys = map[string]DataObjectKeys{
		"secret1": NewDataObjectKeys(map[string]string{"conf.yaml": ""}, nil),
	}

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.True(t, len(model.GetRuntimeObjects()) > 0)

	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)

	assert.Equal(t, 2, len(deployment.container().VolumeMounts))
	assert.Equal(t, 0, len(deployment.container().Args))
	assert.Equal(t, 2, len(deployment.podSpec().Volumes))
	assert.True(t, checkIfContainVolumes(deployment.podSpec().Volumes, utils.GenerateVolumeNameFromCmOrSecret("secret1")))
}

func TestSpecifiedSecretFilesWithDataAndKey(t *testing.T) {

	bs := *secretFilesTestBackstage.DeepCopy()
	sf := &bs.Spec.Application.ExtraFiles.Secrets
	*sf = append(*sf, api.FileObjectRef{Name: "secret1", Key: "conf.yaml"})
	testObj := createBackstageTest(bs).withDefaultConfig(true).
		addToDefaultConfig("secret-files.yaml", "raw-secret-files.yaml")

	testObj.externalConfig.ExtraFileSecretKeys = map[string]DataObjectKeys{
		"secret1": NewDataObjectKeys(nil, map[string][]byte{"conf.yaml": []byte("")}),
	}

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.True(t, len(model.GetRuntimeObjects()) > 0)

	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)

	assert.Equal(t, 2, len(deployment.container().VolumeMounts))
	assert.Equal(t, 0, len(deployment.container().Args))
	assert.Equal(t, 2, len(deployment.podSpec().Volumes))
	assert.True(t, checkIfContainVolumes(deployment.podSpec().Volumes, "secret1"))

}

func TestSpecifiedSecretFilesWithContainers(t *testing.T) {

	bs := *secretFilesTestBackstage.DeepCopy()
	sf := &bs.Spec.Application.ExtraFiles.Secrets

	*sf = append(
		*sf,
		api.FileObjectRef{
			Name:       "secret1",
			Key:        "conf1.yaml",
			Containers: []string{"install-dynamic-plugins", "another-container"},
		},
	)
	*sf = append(
		*sf, api.FileObjectRef{Name: "secret2", MountPath: "/custom/path", Containers: []string{"install-dynamic-plugins"}},
	)
	*sf = append(*sf, api.FileObjectRef{Name: "secret3", MountPath: "rel", Containers: []string{"*"}})

	testObj := createBackstageTest(bs).withDefaultConfig(true).
		addToDefaultConfig("deployment.yaml", "multicontainer-deployment.yaml")

	testObj.externalConfig.ExtraFileSecretKeys = map[string]DataObjectKeys{}
	testObj.externalConfig.ExtraFileSecretKeys["secret1"] = NewDataObjectKeys(map[string]string{"conf1.yaml": "data"}, nil)
	testObj.externalConfig.ExtraFileSecretKeys["secret2"] = NewDataObjectKeys(map[string]string{"conf2.yaml": "data"}, nil)
	testObj.externalConfig.ExtraFileSecretKeys["secret3"] = NewDataObjectKeys(map[string]string{"conf3.yaml": "data"}, nil)

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.True(t, len(model.GetRuntimeObjects()) > 0)

	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)

	assert.Equal(t, 3, len(deployment.containerByName("install-dynamic-plugins").VolumeMounts))
	assert.Equal(t, 1, len(deployment.containerByName("backstage-backend").VolumeMounts))
	assert.Equal(t, "secret3", deployment.containerByName("backstage-backend").VolumeMounts[0].Name)
	assert.Equal(t, 2, len(deployment.containerByName("another-container").VolumeMounts))

}

func TestSecretFilesWithNonExistedContainerFailed(t *testing.T) {
	bs := *configMapFilesTestBackstage.DeepCopy()
	bs.Spec.Application = &api.Application{
		ExtraFiles: &api.ExtraFiles{
			ConfigMaps: []api.FileObjectRef{
				{
					Name:       "secretName",
					Containers: []string{"another-container"},
				},
			},
		},
	}

	testObj := createBackstageTest(bs).withDefaultConfig(true)

	_, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.ErrorContains(t, err, "not found")

}

func TestReplaceSecretFiles(t *testing.T) {

	bs := *secretFilesTestBackstage.DeepCopy()
	sf := &bs.Spec.Application.ExtraFiles.Secrets
	*sf = append(*sf, api.FileObjectRef{Name: "secret1", MountPath: DefaultMountDir})

	testObj := createBackstageTest(bs).withDefaultConfig(true).
		addToDefaultConfig("secret-files.yaml", "raw-secret-files.yaml")

	testObj.externalConfig.ExtraFileSecretKeys = map[string]DataObjectKeys{
		"secret1": NewDataObjectKeys(map[string]string{"dynamic-plugins321.yaml": "new"}, nil),
	}

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)

	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)

	// secret1 is replacing secret from default
	assert.Equal(t, 1, len(deployment.container().VolumeMounts))
	// assert.Equal(t, DefaultMountDir+"/dynamic-plugins321.yaml", deployment.container().VolumeMounts[0].MountPath)

}
