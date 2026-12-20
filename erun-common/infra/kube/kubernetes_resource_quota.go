package kube

import (
	"context"
	"fmt"
	"strings"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Deterministic names make a re-applied deploy update the same objects.
const (
	resourceQuotaName = "erun-quota"
	limitRangeName    = "erun-limits"
)

// The LimitRange defaults unsized pods so the quota does not reject them. defaultRequest
// is a small fixed value: a request equal to the cap would make the cap a minimum node size.
func namespaceResourceQuotaManifest(namespace string, quota model.NamespaceResourceQuota) string {
	return fmt.Sprintf(`apiVersion: v1
kind: ResourceQuota
metadata:
  name: %s
  namespace: %s
spec:
  hard:
    limits.cpu: %q
    limits.memory: %q
    requests.storage: %q
---
apiVersion: v1
kind: LimitRange
metadata:
  name: %s
  namespace: %s
spec:
  limits:
    - type: Container
      default:
        cpu: %q
        memory: %q
      defaultRequest:
        cpu: %q
        memory: %q
`,
		resourceQuotaName, namespace,
		quota.CPU, quota.Memory, quota.Storage,
		limitRangeName, namespace,
		quota.CPU, quota.Memory,
		config.DefaultLimitRangeDefaultRequestCPU, config.DefaultLimitRangeDefaultRequestMemory,
	)
}

// TraceApplyKubernetesResourceQuota traces the namespace cap; a zero quota traces nothing.
func TraceApplyKubernetesResourceQuota(ctx core.Context, contextName, namespace string, quota model.NamespaceResourceQuota) {
	if quota.IsZero() || strings.TrimSpace(namespace) == "" {
		return
	}
	args := []string{}
	if contextName = strings.TrimSpace(contextName); contextName != "" {
		args = append(args, "--context", contextName)
	}
	args = append(args, "apply", "-n", namespace, "-f", "-")
	ctx.TraceCommand("", "kubectl", args...)
}

// EnsureKubernetesResourceQuota applies the namespace's ResourceQuota and LimitRange; a zero quota is a no-op.
func EnsureKubernetesResourceQuota(contextName, namespace string, quota model.NamespaceResourceQuota) error {
	if quota.IsZero() {
		return nil
	}
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return fmt.Errorf("namespace is required to apply a resource quota")
	}
	contextName = strings.TrimSpace(contextName)
	clientset, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return fmt.Errorf("failed to apply resource quota in namespace %q context %q: %w", namespace, contextName, err)
	}
	quotaObject := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: resourceQuotaName, Namespace: namespace}, Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
		corev1.ResourceLimitsCPU:       resource.MustParse(quota.CPU),
		corev1.ResourceLimitsMemory:    resource.MustParse(quota.Memory),
		corev1.ResourceRequestsStorage: resource.MustParse(quota.Storage),
	}}}
	quotas := clientset.CoreV1().ResourceQuotas(namespace)
	liveQuota, err := quotas.Get(context.Background(), resourceQuotaName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = quotas.Create(context.Background(), quotaObject, metav1.CreateOptions{})
	} else if err == nil {
		quotaObject.ResourceVersion = liveQuota.ResourceVersion
		_, err = quotas.Update(context.Background(), quotaObject, metav1.UpdateOptions{})
	}
	if err != nil {
		return fmt.Errorf("failed to apply ResourceQuota in namespace %q context %q: %w", namespace, contextName, err)
	}
	limit := &corev1.LimitRange{ObjectMeta: metav1.ObjectMeta{Name: limitRangeName, Namespace: namespace}, Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{Type: corev1.LimitTypeContainer,
		Default:        corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(quota.CPU), corev1.ResourceMemory: resource.MustParse(quota.Memory)},
		DefaultRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(config.DefaultLimitRangeDefaultRequestCPU), corev1.ResourceMemory: resource.MustParse(config.DefaultLimitRangeDefaultRequestMemory)},
	}}}}
	limits := clientset.CoreV1().LimitRanges(namespace)
	liveLimit, err := limits.Get(context.Background(), limitRangeName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = limits.Create(context.Background(), limit, metav1.CreateOptions{})
	} else if err == nil {
		limit.ResourceVersion = liveLimit.ResourceVersion
		_, err = limits.Update(context.Background(), limit, metav1.UpdateOptions{})
	}
	if err != nil {
		return fmt.Errorf("failed to apply LimitRange in namespace %q context %q: %w", namespace, contextName, err)
	}
	return nil
}
