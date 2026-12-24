package observe

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"k8s.io/client-go/dynamic"

	"github.com/sophium/erun/erun-common/base/core"

	"github.com/sophium/erun/erun-common/infra/kube"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// RunObserveKubectl keeps the trace-facing argv contract while executing supported get
// operations through client-go. It returns kubectl-shaped JSON/name output to callers.
func RunObserveKubectl(args []string) (stdout []byte, stderr string, err error) {
	if core.HasBinaryOverride("kubectl") {
		out, e := core.Command("kubectl", args...).Output()
		return out, core.StderrFromExitError(e), e
	}
	contextName, namespace, resource, name, selector, output := parseObserveGetArgs(args)
	if resource == "" {
		return nil, "unsupported kubectl operation", fmt.Errorf("observe supports kubectl get only")
	}
	gvr, resourceName := observeResource(resource)
	if resourceName == "" {
		return nil, "unsupported resource", fmt.Errorf("unsupported Kubernetes resource %q", resource)
	}
	if namespace == "" {
		var e error
		namespace, e = kube.KubernetesContextNamespace(contextName)
		if e != nil {
			return nil, e.Error(), e
		}
	}
	client, err := kube.DynamicClientForContext(contextName)
	if err != nil {
		return nil, err.Error(), err
	}
	resourceClient := client.Resource(gvr).Namespace(namespace)
	if name != "" {
		return readObject(resourceClient, name, resourceName, output)
	}
	if output == "wide" && gvr.Resource == "pods" {
		return widePods(contextName, namespace, selector)
	}
	return readList(resourceClient, selector, resourceName, output)
}

func observeJSONPath(object map[string]any, expression string) (string, error) {
	expression = strings.TrimSpace(expression)
	if !strings.HasPrefix(expression, "{") || !strings.HasSuffix(expression, "}") {
		return "", fmt.Errorf("unsupported kubectl jsonpath %q", expression)
	}
	path := strings.Trim(strings.TrimSpace(expression[1:len(expression)-1]), ".")
	if !strings.HasPrefix(path, "data.") {
		return "", fmt.Errorf("unsupported kubectl jsonpath %q", expression)
	}
	key := strings.ReplaceAll(strings.TrimPrefix(path, "data."), `\.`, ".")
	data, ok := object["data"].(map[string]any)
	if !ok {
		return "", nil
	}
	value, ok := data[key].(string)
	if !ok {
		return "", nil
	}
	return value, nil
}

func parseObserveGetArgs(args []string) (contextName, namespace, resource, name, selector, output string) {
	values := map[string]*string{"--context": &contextName, "-n": &namespace, "--namespace": &namespace, "-l": &selector, "--selector": &selector, "-o": &output, "--output": &output, "get": &resource}
	for i := 0; i+1 < len(args); i++ {
		dst := values[args[i]]
		if dst == nil {
			continue
		}
		i++
		*dst = args[i]
		if dst == &resource && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			i++
			name = args[i]
		}
	}
	return strings.TrimSpace(contextName), strings.TrimSpace(namespace), strings.TrimSpace(resource), strings.TrimSpace(name), strings.TrimSpace(selector), strings.TrimSpace(output)
}

func observeResource(input string) (schema.GroupVersionResource, string) {
	name := strings.ToLower(strings.TrimSpace(input))
	base := strings.Split(name, ".")[0]
	mapping := map[string]schema.GroupVersionResource{
		"deployment": {Group: "apps", Version: "v1", Resource: "deployments"},
		"events":     {Version: "v1", Resource: "events"},
		"pod":        {Version: "v1", Resource: "pods"}, "pods": {Version: "v1", Resource: "pods"},
		"service": {Version: "v1", Resource: "services"}, "services": {Version: "v1", Resource: "services"},
		"secret": {Version: "v1", Resource: "secrets"}, "secrets": {Version: "v1", Resource: "secrets"},
		"resourcequota": {Version: "v1", Resource: "resourcequotas"}, "resourcequotas": {Version: "v1", Resource: "resourcequotas"},
		"limitrange": {Version: "v1", Resource: "limitranges"}, "limitranges": {Version: "v1", Resource: "limitranges"},
		"ingress": {Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}, "ingresses": {Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"},
		"certificate": {Group: "cert-manager.io", Version: "v1", Resource: "certificates"}, "certificates": {Group: "cert-manager.io", Version: "v1", Resource: "certificates"},
		"certificaterequest": {Group: "cert-manager.io", Version: "v1", Resource: "certificaterequests"}, "certificaterequests": {Group: "cert-manager.io", Version: "v1", Resource: "certificaterequests"},
		"order": {Group: "acme.cert-manager.io", Version: "v1", Resource: "orders"}, "orders": {Group: "acme.cert-manager.io", Version: "v1", Resource: "orders"},
		"challenge": {Group: "acme.cert-manager.io", Version: "v1", Resource: "challenges"}, "challenges": {Group: "acme.cert-manager.io", Version: "v1", Resource: "challenges"},
	}
	gvr, ok := mapping[base]
	if !ok {
		return schema.GroupVersionResource{}, ""
	}
	kind := strings.TrimSuffix(gvr.Resource, "s")
	if gvr.Resource == "ingresses" {
		kind = "ingress"
	}
	if gvr.Resource == "services" {
		kind = "service"
	}
	if gvr.Resource == "secrets" {
		kind = "secret"
	}
	if gvr.Resource == "pods" {
		kind = "pod"
	}
	if gvr.Resource == "resourcequotas" {
		kind = "resourcequota"
	}
	if gvr.Resource == "limitranges" {
		kind = "limitrange"
	}
	if gvr.Resource == "certificaterequests" {
		kind = "certificaterequest"
	}
	return gvr, kind
}

// KubectlErrorMessage folds sanitized stderr into err, collapsing klog's per-retry
// "Unhandled Error" frames.

func readList(resourceClient dynamic.ResourceInterface, selector, resourceName, output string) ([]byte, string, error) {
	list, err := resourceClient.List(context.Background(), metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, err.Error(), err
	}
	if output == "name" {
		var names strings.Builder
		for _, item := range list.Items {
			fmt.Fprintf(&names, "%s/%s\n", resourceName, item.GetName())
		}
		return []byte(names.String()), "", nil
	}
	encoded, marshalErr := json.Marshal(list)
	return encoded, "", marshalErr
}

func widePods(contextName, namespace, selector string) ([]byte, string, error) {
	c, e := kube.KubernetesClientsetForContext(contextName)
	if e != nil {
		return nil, e.Error(), e
	}
	var table metav1.Table
	raw, e := c.CoreV1().RESTClient().Get().Namespace(namespace).Resource("pods").Param("labelSelector", selector).SetHeader("Accept", "application/json;as=Table;v=v1;g=meta.k8s.io").DoRaw(context.Background())
	if e == nil {
		e = json.Unmarshal(raw, &table)
	}
	if e != nil {
		return nil, e.Error(), e
	}
	var b strings.Builder
	for _, col := range table.ColumnDefinitions {
		fmt.Fprintf(&b, "%s\t", strings.ToUpper(col.Name))
	}
	for _, row := range table.Rows {
		b.WriteByte('\n')
		for _, cell := range row.Cells {
			fmt.Fprintf(&b, "%v\t", cell)
		}
	}
	return []byte(b.String()), "", nil
}

func readObject(resourceClient dynamic.ResourceInterface, name, resourceName, output string) ([]byte, string, error) {
	object, getErr := resourceClient.Get(context.Background(), name, metav1.GetOptions{})
	if getErr != nil {
		return nil, getErr.Error(), getErr
	}
	if strings.HasPrefix(output, "jsonpath=") {
		value, pathErr := observeJSONPath(object.Object, strings.TrimPrefix(output, "jsonpath="))
		if pathErr != nil {
			return nil, pathErr.Error(), pathErr
		}
		return []byte(value), "", nil
	}
	if output == "name" {
		return []byte(resourceName + "/" + name + "\n"), "", nil
	}
	encoded, marshalErr := json.Marshal(object)
	return encoded, "", marshalErr
}
