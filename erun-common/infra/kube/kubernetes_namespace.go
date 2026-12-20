package kube

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func kubernetesContextArgs(contextName string) []string {
	if contextName = strings.TrimSpace(contextName); contextName != "" {
		return []string{"--context", contextName}
	}
	return nil
}

// NamespaceDeleteTimeout bounds the wait so a namespace stuck on a finalizer
// cannot block the caller indefinitely.
const NamespaceDeleteTimeout = 20 * time.Minute

// NamespaceTerminationBlockedError names a namespace still terminating after NamespaceDeleteTimeout, with its conditions.
type NamespaceTerminationBlockedError struct{ Namespace, Detail string }

func (e *NamespaceTerminationBlockedError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("namespace %q did not finish terminating within %s", e.Namespace, NamespaceDeleteTimeout)
	}
	return fmt.Sprintf("namespace %q did not finish terminating within %s:\n%s", e.Namespace, NamespaceDeleteTimeout, e.Detail)
}

// NamespaceDeleteRefusedError names a delete the cluster never accepted; unlike a blocked termination, no wait happened and finalizers are not involved.
type NamespaceDeleteRefusedError struct{ Namespace, Detail string }

func (e *NamespaceDeleteRefusedError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("namespace %q was not deleted: the cluster refused the request", e.Namespace)
	}
	return fmt.Sprintf("namespace %q was not deleted: the cluster refused the request:\n%s", e.Namespace, e.Detail)
}

func TraceEnsureKubernetesNamespace(ctx core.Context, contextName, namespace string) {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return
	}
	ctx.TraceCommand("", "kubectl", kubectlGetNamespaceArgs(contextName, namespace)...)
	if ctx.DryRun {
		ctx.Trace("deploy: namespace " + namespace + " is created if the check above reports it missing")
		return
	}
	if exists, err := kubernetesNamespaceExists(contextName, namespace); err == nil && exists {
		return
	}
	ctx.TraceCommand("", "kubectl", append(kubernetesContextArgs(contextName), "create", "namespace", namespace)...)
}

func EnsureKubernetesNamespace(contextName, namespace string) error {
	contextName, namespace = strings.TrimSpace(contextName), strings.TrimSpace(namespace)
	if namespace == "" {
		return fmt.Errorf("namespace is required")
	}
	exists, err := libraryKubernetesNamespaceExists(contextName, namespace)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	clientset, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return fmt.Errorf("failed to ensure kubernetes namespace %q in context %q: %w", namespace, contextName, err)
	}
	_, err = clientset.CoreV1().Namespaces().Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to ensure kubernetes namespace %q in context %q: %w", namespace, contextName, err)
	}
	return nil
}

func TraceDeleteKubernetesNamespace(ctx core.Context, contextName, namespace string) {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return
	}
	traceRetractACMEChallenges(ctx, contextName, namespace)
	args := append(kubernetesContextArgs(contextName), "delete", "namespace", namespace, "--ignore-not-found", "--timeout", NamespaceDeleteTimeout.String())
	ctx.TraceCommand("", "kubectl", args...)
}

func traceRetractACMEChallenges(ctx core.Context, contextName, namespace string) {
	ctx.TraceCommand("", "kubectl", append(kubernetesContextArgs(contextName), "-n", namespace, "delete", "certificates.cert-manager.io", "--all", "--ignore-not-found", "--timeout", acmeRetractTimeout.String())...)
	ctx.TraceCommand("", "kubectl", append(kubernetesContextArgs(contextName), "-n", namespace, "get", "challenges.acme.cert-manager.io", "-o", "name")...)
}

const acmeRetractTimeout = 90 * time.Second

func DeleteKubernetesNamespace(contextName, namespace string) error {
	contextName, namespace = strings.TrimSpace(contextName), strings.TrimSpace(namespace)
	if namespace == "" {
		return nil
	}
	retractionNote := retractACMEChallenges(contextName, namespace)
	clientset, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return fmt.Errorf("failed to delete kubernetes namespace %q in context %q: %w", namespace, contextName, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), NamespaceDeleteTimeout)
	defer cancel()
	err = clientset.CoreV1().Namespaces().Delete(ctx, namespace, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to delete kubernetes namespace %q in context %q: %w", namespace, contextName, err)
	}
	for {
		_, getErr := clientset.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			return nil
		}
		if getErr != nil && ctx.Err() == nil {
			return fmt.Errorf("failed waiting for kubernetes namespace %q in context %q: %w", namespace, contextName, getErr)
		}
		select {
		case <-ctx.Done():
			conditions := namespaceTerminationConditions(contextName, namespace)
			if conditions == "" {
				conditions = retractionNote
			}
			return &NamespaceTerminationBlockedError{Namespace: namespace, Detail: conditions}
		case <-time.After(2 * time.Second):
		}
	}
}

func retractACMEChallenges(contextName, namespace string) string {
	ctx, cancel := context.WithTimeout(context.Background(), acmeRetractTimeout)
	defer cancel()
	client, err := dynamicClientForContext(contextName)
	if err != nil {
		return fmt.Sprintf("the pre-teardown ACME challenge retraction could not run (%s); if a challenge is still finalizing it will hold this namespace until the namespace delete times out", err)
	}
	challenges := client.Resource(schema.GroupVersionResource{Group: "acme.cert-manager.io", Version: "v1", Resource: "challenges"}).Namespace(namespace)
	certificates := client.Resource(schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}).Namespace(namespace)
	if _, err := challenges.List(ctx, metav1.ListOptions{Limit: 1}); err != nil {
		if apierrors.IsNotFound(err) || strings.Contains(strings.ToLower(err.Error()), "the server could not find the requested resource") {
			return ""
		}
		return fmt.Sprintf("the pre-teardown ACME challenge retraction could not run (%s); if a challenge is still finalizing it will hold this namespace until the namespace delete times out", err)
	}
	if err := certificates.DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Sprintf("deleting this namespace's cert-manager Certificates before teardown did not succeed (%s); a challenge still finalizing will hold the namespace until the delete times out", err)
	}
	for {
		list, err := challenges.List(ctx, metav1.ListOptions{Limit: 1})
		if apierrors.IsNotFound(err) || err == nil && len(list.Items) == 0 {
			return ""
		}
		if err != nil {
			return fmt.Sprintf("checking this namespace's ACME challenges after Certificate deletion failed (%s); a challenge still finalizing will hold the namespace until the delete times out", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Sprintf("this namespace's ACME challenges had not finalized %s after its Certificates were deleted; the namespace delete may wait on their finalizer", acmeRetractTimeout)
		case <-time.After(2 * time.Second):
		}
	}
}

func namespaceTerminationConditions(contextName, namespace string) string {
	clientset, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return ""
	}
	object, err := clientset.CoreV1().Namespaces().Get(context.Background(), namespace, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	var raw strings.Builder
	for _, condition := range object.Status.Conditions {
		fmt.Fprintf(&raw, "%s=%s\t%s\n", condition.Type, condition.Status, condition.Message)
	}
	return formatNamespaceConditions(raw.String())
}

func formatNamespaceConditions(raw string) string {
	type condition struct{ key, message string }
	var conditions []condition
	maxKey := 0
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 2)
		key, message := strings.TrimSpace(parts[0]), ""
		if len(parts) > 1 {
			message = strings.TrimSpace(parts[1])
		}
		if len(key) > maxKey {
			maxKey = len(key)
		}
		conditions = append(conditions, condition{key, message})
	}
	lines := make([]string, 0, len(conditions))
	for _, c := range conditions {
		lines = append(lines, fmt.Sprintf("%-*s  %s", maxKey, c.key, c.message))
	}
	return strings.Join(lines, "\n")
}

func kubernetesNamespaceExists(contextName, namespace string) (bool, error) {
	return libraryKubernetesNamespaceExists(contextName, namespace)
}

func KubernetesResourceNotFound(message string) bool {
	message = strings.ToLower(strings.TrimSpace(message))
	return strings.Contains(message, "notfound") || strings.Contains(message, "not found")
}
