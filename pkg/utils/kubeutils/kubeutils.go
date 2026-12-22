// Package kubeutils holds the helpers that need the Kubernetes API machinery.
//
// They are kept apart from pkg/utils deliberately. Go links at package
// granularity, so anything importing pkg/utils would otherwise pull in
// apimachinery, controller-runtime and kustomize/kyaml - which is most of the
// plugin-installer binary's size, for the sake of a few env var helpers.
// pkg/utils must stay free of Kubernetes imports; put anything that needs them
// here.
package kubeutils

import (
	"fmt"
	"regexp"
	"strings"

	kyaml "sigs.k8s.io/kustomize/kyaml/yaml"
	"sigs.k8s.io/kustomize/kyaml/yaml/merge2"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"k8s.io/apimachinery/pkg/util/yaml"
)

func AddAnnotation(object client.Object, name string, value string) {
	if object.GetAnnotations() == nil {
		object.SetAnnotations(map[string]string{})
	}
	object.GetAnnotations()[name] = value
}

// ReadYamls reads and unmarshalls yaml with potentially multiple objects of the same type
// manifest - yaml content
// platformPatch - yaml content with platform specific patch, to be merged with manifest if exists
// scheme - runtime.Scheme
func ReadYamls(manifest []byte, platformPatch []byte, scheme runtime.Scheme) ([]client.Object, error) {
	sep := regexp.MustCompile(`(?m)^---\s*$`)
	rawDocs := sep.Split(string(manifest), -1)

	objects := []client.Object{}
	for _, raw := range rawDocs {
		doc := strings.TrimSpace(raw)
		if doc == "" {
			continue
		}

		mergedDoc := doc
		if platformPatch != nil {
			m, err := merge2.MergeStrings(string(platformPatch), doc, false, kyaml.MergeOptions{})
			if err != nil {
				return nil, fmt.Errorf("failed to merge platform patch: %w", err)
			}
			mergedDoc = m
		}

		u := &unstructured.Unstructured{}
		if err := yaml.Unmarshal([]byte(mergedDoc), &u.Object); err != nil {
			return nil, fmt.Errorf("failed to unmarshal YAML to unstructured: %w", err)
		}

		// Try to instantiate a typed object from scheme using the Unstructured's GVK.
		var typed client.Object
		gvk := u.GroupVersionKind()
		if obj, err := (&scheme).New(gvk); err == nil {
			// Convert unstructured map into the concrete object returned by scheme.
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, obj); err != nil {
				return nil, fmt.Errorf("convert to typed object %v: %w", gvk, err)
			}
			co, ok := obj.(client.Object)
			if !ok {
				return nil, fmt.Errorf("converted object does not implement client.Object, type=%T", obj)
			}
			typed = co
		} else {
			return nil, fmt.Errorf("create new object from scheme for GVK %v: %w", gvk, err)
		}

		if err := checkObjectKind(typed, &scheme); err != nil {
			return nil, err
		}

		objects = append(objects, typed)
	}

	return objects, nil
}

func checkObjectKind(object client.Object, scheme *runtime.Scheme) error {
	gvks, _, err := scheme.ObjectKinds(object)
	if err != nil {
		return fmt.Errorf("failed to obtain object Kind: %w", err)
	}

	for _, gvk := range gvks {
		if object.GetObjectKind().GroupVersionKind() == gvk {
			return nil
		}
	}

	return fmt.Errorf(
		"GroupVersionKind not match, found: %v, expected: %v", object.GetObjectKind().GroupVersionKind(), gvks,
	)

}

func GetObjectKind(object client.Object, scheme *runtime.Scheme) *schema.GroupVersionKind {
	gvks, _, err := scheme.ObjectKinds(object)
	if err != nil {
		return nil
	}
	return &gvks[0]
}
