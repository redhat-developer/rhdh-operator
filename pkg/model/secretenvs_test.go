package model

import (
	"context"
	"strings"
	"testing"

	"github.com/redhat-developer/rhdh-operator/pkg/model/multiobject"
	"github.com/redhat-developer/rhdh-operator/pkg/platform"

	"k8s.io/utils/ptr"

	"github.com/redhat-developer/rhdh-operator/api"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/stretchr/testify/assert"
)

var secretEnvsTestBackstage = api.Backstage{
	ObjectMeta: metav1.ObjectMeta{
		Name: "bs",
	},
	Spec: api.BackstageSpec{
		Database: &api.Database{
			EnableLocalDb: ptr.To(false),
		},
	},
}

func TestDefaultSecretEnvFrom(t *testing.T) {

	bs := *secretEnvsTestBackstage.DeepCopy()

	testObj := createBackstageTest(bs).withDefaultConfig(true).addToDefaultConfig(SecretEnvsKey, "raw-sec-envs.yaml")

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	bscontainer := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).container()
	assert.NotNil(t, bscontainer)

	assert.Equal(t, 1, len(bscontainer.EnvFrom))
	assert.Equal(t, 0, len(bscontainer.Env))

}

func TestDefaultMultiSecretEnv(t *testing.T) {

	bs := *secretEnvsTestBackstage.DeepCopy()

	testObj := createBackstageTest(bs).withDefaultConfig(true).
		addToDefaultConfig("deployment.yaml", "multicontainer-deployment.yaml").
		addToDefaultConfig(SecretEnvsKey, "raw-multi-secret.yaml")

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	assert.Equal(t, 4, len(model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).allContainers()))
	assert.Equal(t, 3, len(model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).container().EnvFrom))
	assert.Equal(
		t, 2,
		len(model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).containerByName("install-dynamic-plugins").EnvFrom),
	)
	assert.Equal(
		t, 1, len(model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).containerByName("another-container").EnvFrom),
	)
	secretEnvs := model.GetRuntimeObject(SecretEnvsKey)
	assert.NotNil(t, secretEnvs)
	obj := secretEnvs.Object()
	mo := obj.(*multiobject.MultiObject)
	assert.Equal(t, 3, len(mo.Items))
	assert.True(t, strings.HasPrefix(mo.Items[0].GetName(), "backstage-envs-"+bs.Name))
}

func TestSpecifiedSecretEnvs(t *testing.T) {

	bs := *secretEnvsTestBackstage.DeepCopy()
	bs.Spec.Application = &api.Application{
		ExtraEnvs: &api.ExtraEnvs{
			Secrets: []api.EnvObjectRef{},
		},
	}

	bs.Spec.Application.ExtraEnvs.Secrets = append(bs.Spec.Application.ExtraEnvs.Secrets,
		api.EnvObjectRef{Name: "secName", Key: "ENV1"})

	testObj := createBackstageTest(bs).withDefaultConfig(true)
	testObj.externalConfig.ExtraEnvConfigMapKeys = map[string]DataObjectKeys{}
	testObj.externalConfig.ExtraEnvConfigMapKeys["secName"] = NewDataObjectKeys(map[string]string{"secName": "ENV1"}, nil)

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	bscontainer := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).container()
	assert.NotNil(t, bscontainer)
	assert.Equal(t, 1, len(bscontainer.Env))

	assert.NotNil(t, bscontainer.Env[0])
	assert.Equal(t, "ENV1", bscontainer.Env[0].ValueFrom.SecretKeyRef.Key)

}

func TestSpecifiedSecretEnvsWithContainers(t *testing.T) { //nolint:dupl // parallel to the ConfigMap test

	bs := *secretEnvsTestBackstage.DeepCopy()
	bs.Spec.Application = &api.Application{
		ExtraEnvs: &api.ExtraEnvs{
			Secrets: []api.EnvObjectRef{
				{
					Name:       "secName",
					Key:        "ENV1",
					Containers: []string{"install-dynamic-plugins", "another-container"},
				},
			},
		},
	}

	testObj := createBackstageTest(bs).withDefaultConfig(true).
		addToDefaultConfig("deployment.yaml", "multicontainer-deployment.yaml")
	testObj.externalConfig.ExtraEnvSecretKeys = map[string]DataObjectKeys{}
	testObj.externalConfig.ExtraEnvSecretKeys["secName"] = NewDataObjectKeys(map[string]string{"secName": "ENV1"}, nil)

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	cont := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).containerByName("install-dynamic-plugins")
	assert.NotNil(t, cont)
	assert.Equal(t, 1, len(cont.Env))
	assert.NotNil(t, cont.Env[0])
	assert.Equal(t, "ENV1", cont.Env[0].Name)

	cont = model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).containerByName("another-container")
	assert.NotNil(t, cont)
	assert.Equal(t, 1, len(cont.Env))
	assert.NotNil(t, cont.Env[0])
	assert.Equal(t, "ENV1", cont.Env[0].Name)

	cont = model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).containerByName("backstage-backend")
	assert.NotNil(t, cont)
	assert.Equal(t, 0, len(cont.Env))

	// check *
	bs.Spec.Application.ExtraEnvs.Secrets[0].Containers = []string{"*"}

	testObj = createBackstageTest(bs).withDefaultConfig(true).
		addToDefaultConfig("deployment.yaml", "multicontainer-deployment.yaml")
	testObj.externalConfig.ExtraEnvSecretKeys = map[string]DataObjectKeys{}
	testObj.externalConfig.ExtraEnvSecretKeys["secName"] = NewDataObjectKeys(map[string]string{"secName": "ENV1"}, nil)

	model, err = InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)
	assert.Equal(t, 4, len(model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).allContainers()))
	for _, cn := range model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).allContainers() {
		c := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).containerByName(cn)
		assert.Equal(t, 1, len(c.Env))
		assert.NotNil(t, c.Env[0])
		assert.Equal(t, "ENV1", c.Env[0].Name)
	}
}

func TestSecretEnvsWithNonExistedContainerFailed(t *testing.T) {
	bs := *secretEnvsTestBackstage.DeepCopy()
	bs.Spec.Application = &api.Application{
		ExtraEnvs: &api.ExtraEnvs{
			Secrets: []api.EnvObjectRef{
				{
					Name:       "secName",
					Key:        "ENV1",
					Containers: []string{"install-dynamic-plugins", "another-container"},
				},
			},
		},
	}

	testObj := createBackstageTest(bs).withDefaultConfig(true)

	_, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.ErrorContains(t, err, "not found")

}
