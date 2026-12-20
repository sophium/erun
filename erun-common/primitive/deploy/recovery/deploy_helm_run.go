package recovery

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/infra/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/seam/helmdeploy"
)

func ClearHelmReleasePendingOperation(params helmdeploy.HelmReleaseRecoveryParams) error {
	if strings.TrimSpace(params.ReleaseName) == "" {
		return fmt.Errorf("helm release name is required")
	}
	if strings.TrimSpace(params.Namespace) == "" {
		return fmt.Errorf("helm release namespace is required")
	}

	if len(validation.IsValidLabelValue(params.ReleaseName)) > 0 {
		return fmt.Errorf("invalid release label")
	}
	client, err := kube.DynamicClientForContext(params.KubernetesContext)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, kind := range []string{"secrets", "configmaps"} {
		resource := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: kind}).Namespace(params.Namespace)
		items, e := resource.List(ctx, metav1.ListOptions{LabelSelector: helmPendingReleaseOperationSelector(params.ReleaseName)})
		if e != nil {
			return e
		}
		for _, item := range items.Items {
			uid, version := item.GetUID(), item.GetResourceVersion()
			e = resource.Delete(ctx, item.GetName(), metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version}})
			if apierrors.IsNotFound(e) {
				continue
			}
			if e != nil {
				return e
			}
			if params.Verbosity >= core.VerbosityDebug && params.Stdout != nil {
				_, _ = fmt.Fprintf(params.Stdout, "%s/%s deleted\n", kind, item.GetName())
			}
		}
	}
	return nil
}

func IsHelmReleasePendingOperationMessage(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "another operation") &&
		strings.Contains(message, "install/upgrade/rollback") &&
		strings.Contains(message, "in progress")
}
