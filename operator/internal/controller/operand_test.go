/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	componentsv1alpha1 "github.com/opendatahub-io/training-service/operator/api/v1alpha1"
)

func TestOperandFilesEmbedded(t *testing.T) {
	base := operandFiles("base")
	expected := map[string]bool{
		"base/serviceaccount.yaml":   false,
		"base/tokenreview-rbac.yaml": false,
		"base/service.yaml":          false,
		"base/deployment.yaml":       false,
	}
	for _, f := range base {
		if _, ok := expected[f]; ok {
			expected[f] = true
		}
	}
	for f, found := range expected {
		if !found {
			t.Errorf("expected embedded manifest %s not found; got %v", f, base)
		}
	}
}

func TestDecodeYAMLDocs(t *testing.T) {
	raw := []byte(`apiVersion: v1
kind: Service
metadata:
  name: a
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: b
`)
	objs, err := decodeYAMLDocs(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 {
		t.Fatalf("expected 2 objects, got %d", len(objs))
	}
	if objs[0].GetKind() != "Service" || objs[1].GetKind() != "Deployment" {
		t.Fatalf("unexpected kinds: %s, %s", objs[0].GetKind(), objs[1].GetKind())
	}
}

func TestPrepareOperandObject(t *testing.T) {
	ts := &componentsv1alpha1.TrainingService{
		ObjectMeta: metav1.ObjectMeta{Name: TrainingServiceInstanceName, UID: "test-uid"},
	}
	dep := &unstructured.Unstructured{}
	dep.SetAPIVersion("apps/v1")
	dep.SetKind("Deployment")
	dep.SetName("training-service")
	if err := unstructured.SetNestedSlice(dep.Object, []interface{}{
		map[string]interface{}{"name": "training-service", "image": "placeholder"},
		map[string]interface{}{"name": "oauth-proxy", "image": "placeholder"},
	}, "spec", "template", "spec", "containers"); err != nil {
		t.Fatal(err)
	}

	prepareOperandObject(dep, ts, "custom-ns", map[string]string{
		"training-service": "quay.io/modh/training-service:9.9.9",
		"oauth-proxy":      "quay.io/openshift/origin-oauth-proxy:9.9.9",
	})

	if dep.GetNamespace() != "custom-ns" {
		t.Fatalf("expected namespace custom-ns, got %s", dep.GetNamespace())
	}
	if len(dep.GetOwnerReferences()) != 1 || dep.GetOwnerReferences()[0].Name != TrainingServiceInstanceName {
		t.Fatalf("expected owner reference to the TrainingService CR")
	}
	c, _, _ := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "containers")
	if c[0].(map[string]interface{})["image"] != "quay.io/modh/training-service:9.9.9" {
		t.Fatalf("service image not replaced: %v", c[0])
	}
	if c[1].(map[string]interface{})["image"] != "quay.io/openshift/origin-oauth-proxy:9.9.9" {
		t.Fatalf("oauth-proxy image not replaced: %v", c[1])
	}
}

func TestExposureOf(t *testing.T) {
	ts := &componentsv1alpha1.TrainingService{}
	if exposureOf(ts) != componentsv1alpha1.ExposureRoute {
		t.Fatal("expected default exposure Route")
	}
	ts.Spec.Exposure = componentsv1alpha1.ExposureCluster
	if exposureOf(ts) != componentsv1alpha1.ExposureCluster {
		t.Fatal("expected exposure Cluster")
	}
}
