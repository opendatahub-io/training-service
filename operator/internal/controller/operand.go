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
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/yaml"

	componentsv1alpha1 "github.com/opendatahub-io/training-service/operator/api/v1alpha1"
	operandmanifests "github.com/opendatahub-io/training-service/operator/manifests"
)

// operandFS is the embedded operand manifest tree (see operator/manifests).
var operandFS = operandmanifests.FS

const (
	fieldManager = "training-service-operator"

	relatedImageServiceEnv    = "RELATED_IMAGE_TRAINING_SERVICE"
	relatedImageOAuthProxyEnv = "RELATED_IMAGE_OAUTH_PROXY"

	defaultServiceImage    = "quay.io/modh/training-service:0.1.0"
	defaultOAuthProxyImage = "quay.io/openshift/origin-oauth-proxy:latest"

	operandName = "training-service"

	// defaultNamespace mirrors the platform applications namespace used
	// when spec.appNamespace is omitted.
	defaultNamespace = "opendatahub"
)

// applyOperand renders the embedded manifests and applies them into
// spec.appNamespace with server-side apply. Returns the operand
// Deployment so the caller can watch its availability.
func (r *TrainingServiceReconciler) applyOperand(ctx context.Context, ts *componentsv1alpha1.TrainingService) (*appsv1.Deployment, error) {
	logger := log.FromContext(ctx)

	namespace := ts.Spec.AppNamespace
	if namespace == "" {
		namespace = defaultNamespace
	}

	files := operandFiles("base")
	if exposureOf(ts) == componentsv1alpha1.ExposureRoute {
		// The Route is the only extra object in the overlay; base files
		// are already collected above.
		files = append(files, "overlays/route/route.yaml")
	}

	images := map[string]string{
		"training-service": envOrDefault(relatedImageServiceEnv, defaultServiceImage),
		"oauth-proxy":      envOrDefault(relatedImageOAuthProxyEnv, defaultOAuthProxyImage),
	}

	var deployment *appsv1.Deployment
	for _, file := range files {
		raw, err := operandFS.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("reading embedded manifest %s: %w", file, err)
		}
		objs, err := decodeYAMLDocs(raw)
		if err != nil {
			return nil, fmt.Errorf("decoding manifest %s: %w", file, err)
		}
		for _, obj := range objs {
			prepareOperandObject(obj, ts, namespace, images)
			if err := r.Patch(ctx, obj, client.Apply, client.FieldOwner(fieldManager), client.ForceOwnership); err != nil {
				return nil, fmt.Errorf("applying %s %s/%s: %w", obj.GetKind(), obj.GetNamespace(), obj.GetName(), err)
			}
			logger.V(1).Info("operand applied", "kind", obj.GetKind(), "name", obj.GetName(), "namespace", obj.GetNamespace())
			if obj.GetKind() == "Deployment" {
				d := &appsv1.Deployment{}
				if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, d); err != nil {
					return nil, fmt.Errorf("converting Deployment: %w", err)
				}
				deployment = d
			}
		}
	}
	return deployment, nil
}

// operandReady reports whether the operand Deployment is available.
func operandReady(ctx context.Context, r *TrainingServiceReconciler, namespace string) (bool, string, error) {
	var deployment appsv1.Deployment
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: operandName}, &deployment); err != nil {
		return false, "", err
	}
	for _, c := range deployment.Status.Conditions {
		if c.Type == appsv1.DeploymentAvailable && c.Status == "True" {
			return true, "", nil
		}
	}
	reason := "DeploymentProgressing"
	for _, c := range deployment.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Message != "" {
			reason = c.Message
			break
		}
	}
	return false, reason, nil
}

func exposureOf(ts *componentsv1alpha1.TrainingService) componentsv1alpha1.ExposureType {
	if ts.Spec.Exposure == componentsv1alpha1.ExposureCluster {
		return componentsv1alpha1.ExposureCluster
	}
	return componentsv1alpha1.ExposureRoute
}

// operandFiles lists manifest files under dir in the embedded FS.
func operandFiles(dir string) []string {
	var files []string
	entries, err := operandFS.ReadDir(dir)
	if err != nil {
		return files
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") && e.Name() != "kustomization.yaml" {
			files = append(files, dir+"/"+e.Name())
		}
	}
	return files
}

// decodeYAMLDocs splits a multi-doc YAML stream into unstructured objects.
func decodeYAMLDocs(raw []byte) ([]*unstructured.Unstructured, error) {
	var objs []*unstructured.Unstructured
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	var doc bytes.Buffer
	flush := func() error {
		content := bytes.TrimSpace(doc.Bytes())
		doc.Reset()
		if len(content) == 0 || string(content) == "---" {
			return nil
		}
		u := &unstructured.Unstructured{}
		if err := yaml.Unmarshal(content, u); err != nil {
			return err
		}
		if u.Object != nil && u.GetKind() != "" {
			objs = append(objs, u)
		}
		return nil
	}
	for scanner.Scan() {
		line := scanner.Bytes()
		if bytes.Equal(bytes.TrimSpace(line), []byte("---")) {
			if err := flush(); err != nil {
				return nil, err
			}
			continue
		}
		doc.Write(line)
		doc.WriteByte('\n')
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return objs, nil
}

// prepareOperandObject sets the target namespace, owner reference and
// image overrides on a rendered operand object before it is applied.
func prepareOperandObject(obj *unstructured.Unstructured, ts *componentsv1alpha1.TrainingService, namespace string, images map[string]string) {
	// Cluster-scoped operand objects (ClusterRoleBinding) keep their scope.
	if obj.GetKind() != "ClusterRoleBinding" {
		obj.SetNamespace(namespace)
	}

	obj.SetOwnerReferences([]metav1.OwnerReference{
		{
			APIVersion:         componentsv1alpha1.GroupVersion.String(),
			Kind:               "TrainingService",
			Name:               ts.Name,
			UID:                ts.UID,
			Controller:         boolPtr(true),
			BlockOwnerDeletion: boolPtr(true),
		},
	})

	// Replace container images with RELATED_IMAGE_* overrides.
	containers, found, err := unstructured.NestedSlice(obj.Object, "spec", "template", "spec", "containers")
	if err != nil || !found {
		return
	}
	for i, c := range containers {
		cm, ok := c.(map[string]interface{})
		if !ok {
			continue
		}
		name, _, _ := unstructured.NestedString(cm, "name")
		if image, ok := images[name]; ok {
			cm["image"] = image
			containers[i] = cm
		}
	}
	_ = unstructured.SetNestedSlice(obj.Object, containers, "spec", "template", "spec", "containers")

	// The TokenReview ClusterRoleBinding subject namespace must follow
	// the operand namespace.
	if obj.GetKind() == "ClusterRoleBinding" {
		if subjects, found, err := unstructured.NestedSlice(obj.Object, "subjects"); err == nil && found && len(subjects) > 0 {
			if subject, ok := subjects[0].(map[string]interface{}); ok {
				subject["namespace"] = namespace
				subjects[0] = subject
				_ = unstructured.SetNestedSlice(obj.Object, subjects, "subjects")
			}
		}
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func boolPtr(b bool) *bool { return &b }
