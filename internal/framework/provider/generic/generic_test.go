// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package generic_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/hashicorp/terraform-provider-kubernetes/internal/framework/provider"
	"github.com/hashicorp/terraform-provider-kubernetes/internal/mux"
	"github.com/hashicorp/terraform-provider-kubernetes/kubernetes"

	sdkv2 "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8s "k8s.io/client-go/kubernetes"
)

func sdkv2providerMeta() func() any {
	p := kubernetes.Provider()
	p.Configure(context.Background(), sdkv2.NewResourceConfigRaw(nil))
	return p.Meta
}

var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes": providerserver.NewProtocol6WithError(provider.New("test", sdkv2providerMeta())),
}

// testAccMuxProtoV6ProviderFactories serves the full muxed provider, so a provider block in
// the test config (ignore_annotations) reaches the SDKv2 meta. The factory above configures
// that meta from the environment only.
var testAccMuxProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"kubernetes": func() (tfprotov6.ProviderServer, error) {
		return mux.MuxServer(context.Background(), "test")
	},
}

const (
	annotationsAddress = "kubernetes_annotations.test"
	labelsAddress      = "kubernetes_labels.test"
)

func testAccPreCheck(t *testing.T) {
	ctx := context.TODO()
	hasFileCfg := (os.Getenv("KUBE_CTX_AUTH_INFO") != "" && os.Getenv("KUBE_CTX_CLUSTER") != "") ||
		os.Getenv("KUBE_CTX") != "" ||
		os.Getenv("KUBE_CONFIG_PATH") != ""
	hasUserCredentials := os.Getenv("KUBE_USER") != "" && os.Getenv("KUBE_PASSWORD") != ""
	hasClientCert := os.Getenv("KUBE_CLIENT_CERT_DATA") != "" && os.Getenv("KUBE_CLIENT_KEY_DATA") != ""
	hasStaticCfg := (os.Getenv("KUBE_HOST") != "" &&
		os.Getenv("KUBE_CLUSTER_CA_CERT_DATA") != "") &&
		(hasUserCredentials || hasClientCert || os.Getenv("KUBE_TOKEN") != "")

	if !hasFileCfg && !hasStaticCfg && !hasUserCredentials {
		t.Fatalf("File config (KUBE_CTX_AUTH_INFO and KUBE_CTX_CLUSTER) or static configuration"+
			"(%s) or (%s) must be set for acceptance tests",
			strings.Join([]string{
				"KUBE_HOST",
				"KUBE_USER",
				"KUBE_PASSWORD",
				"KUBE_CLUSTER_CA_CERT_DATA",
			}, ", "),
			strings.Join([]string{
				"KUBE_HOST",
				"KUBE_CLIENT_CERT_DATA",
				"KUBE_CLIENT_KEY_DATA",
				"KUBE_CLUSTER_CA_CERT_DATA",
			}, ", "),
		)
	}

	diags := kubernetes.Provider().Configure(ctx, sdkv2.NewResourceConfigRaw(nil))
	if diags.HasError() {
		t.Fatal(diags[0].Summary)
	}
}

func testAccClientset() (k8s.Interface, error) {
	return sdkv2providerMeta()().(kubernetes.KubeClientsets).MainClientset()
}

// kubernetes_annotations only manages annotations on an object that already exists, so the
// tests create their target objects outside Terraform.

func createConfigMap(t *testing.T, name, namespace string, annotations map[string]string) {
	t.Helper()
	conn, err := testAccClientset()
	if err != nil {
		t.Fatal(err)
	}
	cm := corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   namespace,
			Annotations: annotations,
		},
		Data: map[string]string{"key": "value"},
	}
	if _, err := conn.CoreV1().ConfigMaps(namespace).Create(context.Background(), &cm, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func createConfigMapWithLabels(t *testing.T, name, namespace string, labels map[string]string) {
	t.Helper()
	conn, err := testAccClientset()
	if err != nil {
		t.Fatal(err)
	}
	cm := corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    labels,
		},
		Data: map[string]string{"key": "value"},
	}
	if _, err := conn.CoreV1().ConfigMaps(namespace).Create(context.Background(), &cm, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func createNamespace(t *testing.T, name string) {
	t.Helper()
	conn, err := testAccClientset()
	if err != nil {
		t.Fatal(err)
	}
	ns := corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := conn.CoreV1().Namespaces().Create(context.Background(), &ns, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func createCronJob(t *testing.T, name, namespace string) {
	t.Helper()
	conn, err := testAccClientset()
	if err != nil {
		t.Fatal(err)
	}
	cj := batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: batchv1.CronJobSpec{
			Schedule: "0 * * * *",
			JobTemplate: batchv1.JobTemplateSpec{
				Spec: batchv1.JobSpec{
					Template: corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							RestartPolicy: corev1.RestartPolicyNever,
							Containers: []corev1.Container{{
								Name:    "test",
								Image:   "busybox",
								Command: []string{"echo", "hello world"},
							}},
						},
					},
				},
			},
		},
	}
	if _, err := conn.BatchV1().CronJobs(namespace).Create(context.Background(), &cj, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func createDeployment(t *testing.T, name, namespace string) {
	t.Helper()
	conn, err := testAccClientset()
	if err != nil {
		t.Fatal(err)
	}
	d := appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"app": "test"},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{"app": "test"},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:    "test",
						Image:   "busybox",
						Command: []string{"echo", "hello world"},
					}},
				},
			},
		},
	}
	if _, err := conn.AppsV1().Deployments(namespace).Create(context.Background(), &d, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func deleteConfigMapOutOfBand(t *testing.T, name, namespace string) {
	t.Helper()
	conn, err := testAccClientset()
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.CoreV1().ConfigMaps(namespace).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
}

// The CheckDestroy functions assert that destroying kubernetes_annotations removed the keys
// Terraform applied and kept the ones it does not manage, then delete the target object.

func testAccCheckConfigMapAnnotationsDestroy(name, namespace string, managedKeys []string, unmanaged map[string]string) func(*terraform.State) error {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		ctx := context.Background()
		cm, err := conn.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			// The disappears tests delete the object themselves.
			return nil
		}
		if err != nil {
			return err
		}
		if err := checkKeysRemoved(cm.Annotations, managedKeys, unmanaged); err != nil {
			return fmt.Errorf("ConfigMap %s/%s: %w", namespace, name, err)
		}
		return conn.CoreV1().ConfigMaps(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	}
}

func testAccCheckDeploymentAnnotationsDestroy(name, namespace string, managedKeys []string) func(*terraform.State) error {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		ctx := context.Background()
		d, err := conn.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if err := checkKeysRemoved(d.Annotations, managedKeys, nil); err != nil {
			return fmt.Errorf("Deployment %s/%s: %w", namespace, name, err)
		}
		if err := checkKeysRemoved(d.Spec.Template.Annotations, managedKeys, nil); err != nil {
			return fmt.Errorf("Deployment %s/%s template: %w", namespace, name, err)
		}
		return conn.AppsV1().Deployments(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	}
}

func testAccCheckCronJobAnnotationsDestroy(name, namespace string, managedKeys []string) func(*terraform.State) error {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		ctx := context.Background()
		cj, err := conn.BatchV1().CronJobs(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if err := checkKeysRemoved(cj.Annotations, managedKeys, nil); err != nil {
			return fmt.Errorf("CronJob %s/%s: %w", namespace, name, err)
		}
		if err := checkKeysRemoved(cj.Spec.JobTemplate.Spec.Template.Annotations, managedKeys, nil); err != nil {
			return fmt.Errorf("CronJob %s/%s template: %w", namespace, name, err)
		}
		return conn.BatchV1().CronJobs(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	}
}

// testAccCheckConfigMapLabelsDestroy asserts that destroying kubernetes_labels removed the
// keys Terraform applied and kept the ones it does not manage, then deletes the ConfigMap.
func testAccCheckConfigMapLabelsDestroy(name, namespace string, managedKeys []string, unmanaged map[string]string) func(*terraform.State) error {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		ctx := context.Background()
		cm, err := conn.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			// The disappears tests delete the object themselves.
			return nil
		}
		if err != nil {
			return err
		}
		if err := checkKeysRemoved(cm.Labels, managedKeys, unmanaged); err != nil {
			return fmt.Errorf("ConfigMap %s/%s labels: %w", namespace, name, err)
		}
		return conn.CoreV1().ConfigMaps(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	}
}

func checkKeysRemoved(live map[string]string, managedKeys []string, unmanaged map[string]string) error {
	for _, k := range managedKeys {
		if v, ok := live[k]; ok {
			return fmt.Errorf("key %q=%q still present after destroy", k, v)
		}
	}
	for k, want := range unmanaged {
		if got, ok := live[k]; !ok || got != want {
			return fmt.Errorf("unmanaged key %q: want %q, got %q (present: %t)", k, want, got, ok)
		}
	}
	return nil
}

// The live-object checks show what state cannot: an annotation Terraform does not manage,
// which Read filters out of state.

func testAccCheckConfigMapAnnotation(name, namespace, key, want string) func(*terraform.State) error {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		cm, err := conn.CoreV1().ConfigMaps(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if got, ok := cm.Annotations[key]; !ok || got != want {
			return fmt.Errorf("ConfigMap %s/%s annotation %q: want %q, got %q (present: %t)", namespace, name, key, want, got, ok)
		}
		return nil
	}
}

func testAccCheckConfigMapAnnotationAbsent(name, namespace, key string) func(*terraform.State) error {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		cm, err := conn.CoreV1().ConfigMaps(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if got, ok := cm.Annotations[key]; ok {
			return fmt.Errorf("ConfigMap %s/%s annotation %q: want absent, got %q", namespace, name, key, got)
		}
		return nil
	}
}

func testAccCheckConfigMapLabel(name, namespace, key, want string) func(*terraform.State) error {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		cm, err := conn.CoreV1().ConfigMaps(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if got, ok := cm.Labels[key]; !ok || got != want {
			return fmt.Errorf("ConfigMap %s/%s label %q: want %q, got %q (present: %t)", namespace, name, key, want, got, ok)
		}
		return nil
	}
}

func testAccCheckConfigMapLabelAbsent(name, namespace, key string) func(*terraform.State) error {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		cm, err := conn.CoreV1().ConfigMaps(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if got, ok := cm.Labels[key]; ok {
			return fmt.Errorf("ConfigMap %s/%s label %q: want absent, got %q", namespace, name, key, got)
		}
		return nil
	}
}

// testAccCheckConfigMapFieldManagerOwnsLabel shows a field_manager change reached the API:
// the new manager must appear in managedFields as an owner of the label.
func testAccCheckConfigMapFieldManagerOwnsLabel(name, namespace, manager, key string) func(*terraform.State) error {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		cm, err := conn.CoreV1().ConfigMaps(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		for _, mf := range cm.ManagedFields {
			if mf.Manager != manager || mf.FieldsV1 == nil {
				continue
			}
			var fields map[string]any
			if err := json.Unmarshal(mf.FieldsV1.GetRawBytes(), &fields); err != nil {
				return err
			}
			md, _ := fields["f:metadata"].(map[string]any)
			labels, _ := md["f:labels"].(map[string]any)
			if _, ok := labels["f:"+key]; ok {
				return nil
			}
		}
		return fmt.Errorf("ConfigMap %s/%s: field manager %q does not own label %q", namespace, name, manager, key)
	}
}

func testAccCheckDeploymentTemplateAnnotation(name, namespace, key, want string) func(*terraform.State) error {
	return func(_ *terraform.State) error {
		conn, err := testAccClientset()
		if err != nil {
			return err
		}
		d, err := conn.AppsV1().Deployments(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if got, ok := d.Spec.Template.Annotations[key]; !ok || got != want {
			return fmt.Errorf("Deployment %s/%s template annotation %q: want %q, got %q (present: %t)", namespace, name, key, want, got, ok)
		}
		return nil
	}
}
