package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"

	"k8s.io/kubectl/pkg/util/term"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	discoverymemory "k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/client-go/transport/spdy"
	yamlutil "sigs.k8s.io/yaml"
)

// KubernetesContextNames reads kubeconfig context names and the selected name
// with the same clientcmd loader used by KubernetesClientsetForContext.
func KubernetesContextNames() ([]string, string, error) {
	config, err := clientcmd.NewDefaultClientConfigLoadingRules().Load()
	if err != nil {
		return nil, "", err
	}
	names := make([]string, 0, len(config.Contexts))
	for name := range config.Contexts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, strings.TrimSpace(config.CurrentContext), nil
}

// LibraryGetNodesJSON reads the cluster's Nodes with client-go and returns the
// same JSON shape as `kubectl get nodes -o json`.
func LibraryGetNodesJSON(ctx context.Context, contextName string) ([]byte, error) {
	clientset, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return nil, err
	}
	list, err := clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return json.Marshal(list)
}

// LibraryListPodsJSON reads Pods with client-go and returns the same JSON shape
// as `kubectl get pods -o json`. Empty namespace and selector mean all Pods.
func LibraryListPodsJSON(ctx context.Context, contextName, namespace, selector string) ([]byte, error) {
	clientset, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return nil, err
	}
	list, err := clientset.CoreV1().Pods(strings.TrimSpace(namespace)).List(ctx, metav1.ListOptions{LabelSelector: strings.TrimSpace(selector)})
	if err != nil {
		return nil, err
	}
	return json.Marshal(list)
}

// LibraryServiceClusterIP returns a Service ClusterIP, or an empty string when
// the Service does not exist.
func LibraryServiceClusterIP(ctx context.Context, contextName, namespace, name string) (string, error) {
	clientset, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return "", err
	}
	service, err := clientset.CoreV1().Services(strings.TrimSpace(namespace)).Get(ctx, strings.TrimSpace(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(service.Spec.ClusterIP), nil
}

// LibraryPodLogsBySelector collects the selected Pods' logs in stable name
// order, matching `kubectl logs -l ... --prefix` for a single container.
func LibraryPodLogsBySelector(ctx context.Context, contextName, namespace, selector, container string, tail int64) (string, error) {
	clientset, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return "", err
	}
	pods, err := clientset.CoreV1().Pods(strings.TrimSpace(namespace)).List(ctx, metav1.ListOptions{LabelSelector: strings.TrimSpace(selector)})
	if err != nil {
		return "", err
	}
	sort.Slice(pods.Items, func(i, j int) bool { return pods.Items[i].Name < pods.Items[j].Name })
	options := &corev1.PodLogOptions{Container: strings.TrimSpace(container), TailLines: &tail}
	var output strings.Builder
	for _, pod := range pods.Items {
		data, err := clientset.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, options).Do(ctx).Raw()
		if err != nil {
			return "", fmt.Errorf("read logs from pod %s: %w", pod.Name, err)
		}
		for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			if line == "" {
				continue
			}
			fmt.Fprintf(&output, "pod/%s container/%s: %s\n", pod.Name, container, line)
		}
	}
	return strings.TrimSuffix(output.String(), "\n"), nil
}

// LibraryPodMetricsText returns the `kubectl top pod --containers --no-headers`
// columns from the metrics.k8s.io API.
func LibraryPodMetricsText(ctx context.Context, contextName string) (string, error) {
	config, err := kubernetesClientConfigLoader(contextName).ClientConfig()
	if err != nil {
		return "", err
	}
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return "", err
	}
	resource := schema.GroupVersionResource{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods"}
	list, err := client.Resource(resource).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", err
	}
	var output strings.Builder
	for _, item := range list.Items {
		namespace := strings.TrimSpace(item.GetNamespace())
		name := strings.TrimSpace(item.GetName())
		containers, _, err := unstructured.NestedSlice(item.Object, "containers")
		if err != nil {
			return "", fmt.Errorf("read metrics for pod %s/%s: %w", namespace, name, err)
		}
		for _, raw := range containers {
			container, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			containerName, _, _ := unstructured.NestedString(container, "name")
			cpu, _, _ := unstructured.NestedString(container, "usage", "cpu")
			memory, _, _ := unstructured.NestedString(container, "usage", "memory")
			fmt.Fprintf(&output, "%s %s %s %s %s\n", namespace, name, containerName, cpu, memory)
		}
	}
	return strings.TrimSuffix(output.String(), "\n"), nil
}

// LibraryExecInDeployment runs a command in the deployment's first running Pod
// through the Kubernetes exec API, without starting kubectl.
func LibraryExecInDeployment(ctx context.Context, contextName, namespace, deployment, container string, command []string) (string, string, error) {
	var stdout, stderr bytes.Buffer
	err := LibraryExecInDeploymentStreams(ctx, contextName, namespace, deployment, container, command, nil, &stdout, &stderr, false)
	return stdout.String(), stderr.String(), err
}

func execDeploymentLibrary(ctx context.Context, contextName, namespace, deployment, container string, command []string, stdin io.Reader, stdout, stderr io.Writer, tty bool) error {
	config, err := kubernetesClientConfigLoader(contextName).ClientConfig()
	if err != nil {
		return err
	}
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	deploymentObject, err := clientset.AppsV1().Deployments(strings.TrimSpace(namespace)).Get(ctx, strings.TrimSpace(deployment), metav1.GetOptions{})
	if err != nil {
		return err
	}
	selector, err := metav1.LabelSelectorAsSelector(deploymentObject.Spec.Selector)
	if err != nil {
		return err
	}
	pods, err := clientset.CoreV1().Pods(strings.TrimSpace(namespace)).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return err
	}
	selected := preferredPod(pods)
	if selected == nil {
		return fmt.Errorf("deployment %q has no Pods", deployment)
	}
	if container == "" {
		container = selected.Annotations["kubectl.kubernetes.io/default-container"]
		if container == "" && len(selected.Spec.Containers) > 0 {
			container = selected.Spec.Containers[0].Name
		}
	}
	return streamPodCommand(ctx, config, clientset, selected, container, command, stdin, stdout, stderr, tty)
}

// LibraryStartServicePortForward opens a localhost-only port-forward to a Pod
// behind a Service using client-go's SPDY transport. The caller must invoke stop.
func LibraryStartServicePortForward(ctx context.Context, contextName, namespace, serviceName string, remotePort int) (int, func(), error) {
	session, err := LibraryStartServiceForward(ctx, contextName, namespace, serviceName, 0, remotePort)
	if err != nil {
		return 0, nil, err
	}
	return session.LocalPort, session.Stop, nil
}

// LibraryStartServiceForward binds a fixed port or chooses one when localPort is zero.
func LibraryStartServiceForward(ctx context.Context, contextName, namespace, serviceName string, localPort, remotePort int) (*LibraryPortForwardSession, error) {
	config, err := kubernetesClientConfigLoader(contextName).ClientConfig()
	if err != nil {
		return nil, err
	}
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	namespace, serviceName = strings.TrimSpace(namespace), strings.TrimSpace(serviceName)
	service, err := clientset.CoreV1().Services(namespace).Get(ctx, serviceName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if len(service.Spec.Selector) == 0 {
		return nil, fmt.Errorf("service %s has no selector", serviceName)
	}
	targetPort, err := serviceForwardPort(ctx, clientset, namespace, serviceName, service, remotePort)
	if err != nil {
		return nil, err
	}
	return libraryStartPodPortForward(ctx, config, clientset, namespace, labels.Set(service.Spec.Selector).AsSelector().String(), localPort, targetPort)
}

// LibraryPortForwardSession owns a client-go port-forward until Stop or its Done channel closes.
type LibraryPortForwardSession struct {
	LocalPort int
	Stop      func()
	Done      <-chan error
}

func libraryStartPodPortForward(ctx context.Context, config *rest.Config, clientset *kubernetes.Clientset, namespace, selector string, localPort, targetPort int) (*LibraryPortForwardSession, error) {
	pods, err := clientset.CoreV1().Pods(strings.TrimSpace(namespace)).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, err
	}
	sort.Slice(pods.Items, func(i, j int) bool { return pods.Items[i].Name < pods.Items[j].Name })
	var pod *corev1.Pod
	for i := range pods.Items {
		if pods.Items[i].Status.Phase == corev1.PodRunning {
			pod = &pods.Items[i]
			break
		}
	}
	if pod == nil && len(pods.Items) > 0 {
		pod = &pods.Items[0]
	}
	if pod == nil {
		return nil, fmt.Errorf("selector %q in namespace %s has no Pods", selector, namespace)
	}
	request := clientset.CoreV1().RESTClient().Post().Resource("pods").Name(pod.Name).Namespace(pod.Namespace).SubResource("portforward")
	transport, upgrader, err := spdy.RoundTripperFor(config)
	if err != nil {
		return nil, err
	}
	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, "POST", request.URL())
	stop, ready := make(chan struct{}), make(chan struct{})
	forwarder, err := portforward.NewOnAddresses(dialer, []string{"127.0.0.1"}, []string{fmt.Sprintf("%d:%d", localPort, targetPort)}, stop, ready, io.Discard, io.Discard)
	if err != nil {
		return nil, err
	}
	return awaitForward(ctx, forwarder, stop, ready)
}

// LibraryStartDeploymentPortForward forwards to a selected Pod owned by a Deployment.
func LibraryStartDeploymentPortForward(ctx context.Context, contextName, namespace, deployment string, localPort, remotePort int) (*LibraryPortForwardSession, error) {
	config, err := kubernetesClientConfigLoader(contextName).ClientConfig()
	if err != nil {
		return nil, err
	}
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	deploymentObject, err := clientset.AppsV1().Deployments(strings.TrimSpace(namespace)).Get(ctx, strings.TrimSpace(deployment), metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	selector, err := metav1.LabelSelectorAsSelector(deploymentObject.Spec.Selector)
	if err != nil {
		return nil, err
	}
	return libraryStartPodPortForward(ctx, config, clientset, namespace, selector.String(), localPort, remotePort)
}

// dynamicClientForContext creates a dynamic API client using the same kubeconfig loader.
func dynamicClientForContext(contextName string) (dynamic.Interface, error) {
	config, err := kubernetesClientConfigLoader(contextName).ClientConfig()
	if err != nil {
		return nil, err
	}
	return dynamic.NewForConfig(config)
}

// LibraryScaleDeployment updates a Deployment's replica count through the Scale API.
func LibraryScaleDeployment(contextName, namespace, name string, replicas int32) error {
	clientset, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return err
	}
	scale, err := clientset.AppsV1().Deployments(strings.TrimSpace(namespace)).GetScale(context.Background(), strings.TrimSpace(name), metav1.GetOptions{})
	if err != nil {
		return err
	}
	scale.Spec.Replicas = replicas
	_, err = clientset.AppsV1().Deployments(strings.TrimSpace(namespace)).UpdateScale(context.Background(), strings.TrimSpace(name), scale, metav1.UpdateOptions{})
	return err
}

// LibraryDeploymentScaleContext reads desired and ready replicas with cancellation.
func LibraryDeploymentScaleContext(ctx context.Context, contextName, namespace, name string) (bool, int, int, error) {
	clientset, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return false, 1, 0, err
	}
	deployment, err := clientset.AppsV1().Deployments(strings.TrimSpace(namespace)).Get(ctx, strings.TrimSpace(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, 0, 0, nil
	}
	if err != nil {
		return false, 1, 0, err
	}
	desired, ready := 1, int(deployment.Status.ReadyReplicas)
	if deployment.Spec.Replicas != nil {
		desired = int(*deployment.Spec.Replicas)
	}
	return true, desired, ready, nil
}

// DynamicClientForContext exposes the dynamic API client to higher-level Kubernetes read adapters.
func DynamicClientForContext(contextName string) (dynamic.Interface, error) {
	return dynamicClientForContext(contextName)
}

// KubernetesContextNamespace returns the ambient namespace for a context, defaulting to default.
func KubernetesContextNamespace(contextName string) (string, error) {
	config, err := clientcmd.NewDefaultClientConfigLoadingRules().Load()
	if err != nil {
		return "", err
	}
	contextName = strings.TrimSpace(contextName)
	if contextName == "" {
		contextName = strings.TrimSpace(config.CurrentContext)
	}
	selected := config.Contexts[contextName]
	if selected == nil || strings.TrimSpace(selected.Namespace) == "" {
		return metav1.NamespaceDefault, nil
	}
	return strings.TrimSpace(selected.Namespace), nil
}

// LibraryApplyManifest applies one Kubernetes object with server-side apply.
// Discovery maps the GVK, including resources installed as CRDs.
func LibraryApplyManifest(ctx context.Context, contextName, defaultNamespace, fieldManager, manifest string) error {
	raw, err := yamlutil.YAMLToJSON([]byte(manifest))
	if err != nil {
		return fmt.Errorf("decode Kubernetes manifest: %w", err)
	}
	object := &unstructured.Unstructured{}
	if err := json.Unmarshal(raw, &object.Object); err != nil {
		return fmt.Errorf("decode Kubernetes object: %w", err)
	}
	gv, err := schema.ParseGroupVersion(object.GetAPIVersion())
	if err != nil || object.GetKind() == "" || object.GetName() == "" {
		return fmt.Errorf("kubernetes manifest requires valid apiVersion, kind, and metadata.name")
	}
	config, err := kubernetesClientConfigLoader(contextName).ClientConfig()
	if err != nil {
		return err
	}
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(config)
	if err != nil {
		return err
	}
	mapper := restmapper.NewDeferredDiscoveryRESTMapper(discoverymemory.NewMemCacheClient(discoveryClient))
	mapping, err := mapper.RESTMapping(schema.GroupKind{Group: gv.Group, Kind: object.GetKind()}, gv.Version)
	if err != nil {
		return fmt.Errorf("map %s %s to Kubernetes resource: %w", object.GetKind(), object.GetName(), err)
	}
	return applyResource(ctx, client, mapping, object, defaultNamespace, fieldManager)
}

type remoteSizes struct{ term.TerminalSizeQueue }

func (q remoteSizes) Next() *remotecommand.TerminalSize {
	v := q.TerminalSizeQueue.Next()
	if v == nil {
		return nil
	}
	return &remotecommand.TerminalSize{Width: v.Width, Height: v.Height}
}

func applyResource(ctx context.Context, client dynamic.Interface, mapping *meta.RESTMapping, object *unstructured.Unstructured, defaultNamespace, fieldManager string) error {
	resource := client.Resource(mapping.Resource)
	var target dynamic.ResourceInterface = resource
	if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
		if object.GetNamespace() == "" {
			object.SetNamespace(strings.TrimSpace(defaultNamespace))
		}
		target = resource.Namespace(object.GetNamespace())
	}

	raw, err := json.Marshal(object.Object)
	if err != nil {
		return err
	}
	_, err = target.Patch(ctx, object.GetName(), types.ApplyPatchType, raw,
		metav1.PatchOptions{FieldManager: strings.TrimSpace(fieldManager)})
	return err
}

func awaitForward(ctx context.Context, forwarder *portforward.PortForwarder, stop, ready chan struct{}) (*LibraryPortForwardSession, error) {
	forwardErr := make(chan error, 1)
	go func() { forwardErr <- forwarder.ForwardPorts() }()
	stopFn := sync.OnceFunc(func() { close(stop) })
	select {
	case <-ready:
		ports, err := forwarder.GetPorts()
		if err != nil {
			stopFn()
			return nil, err
		}
		go func() {
			select {
			case <-ctx.Done():
				stopFn()
			case <-stop:
			}
		}()
		return &LibraryPortForwardSession{LocalPort: int(ports[0].Local), Stop: stopFn, Done: forwardErr}, nil
	case err := <-forwardErr:
		stopFn()
		if err == nil {
			err = fmt.Errorf("port-forward exited before becoming ready")
		}
		return nil, err
	case <-ctx.Done():
		stopFn()
		return nil, ctx.Err()
	}
}

func serviceForwardPort(ctx context.Context, clientset *kubernetes.Clientset, namespace, serviceName string, service *corev1.Service, remotePort int) (int, error) {
	var targetPort int
	for _, port := range service.Spec.Ports {
		if int(port.Port) != remotePort {
			continue
		}
		if port.TargetPort.IntValue() > 0 {
			targetPort = port.TargetPort.IntValue()
		} else if port.TargetPort.String() != "" {
			selected, listErr := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: labels.Set(service.Spec.Selector).AsSelector().String()})
			if listErr != nil {
				return 0, listErr
			}
			targetPort = namedServicePort(selected, port.TargetPort.String())
		}
		if targetPort == 0 {
			targetPort = int(port.Port)
		}
		break
	}
	if targetPort <= 0 {
		return 0, fmt.Errorf("service %s/%s has no port %d", namespace, serviceName, remotePort)
	}
	return targetPort, nil
}

func streamPodCommand(ctx context.Context, config *rest.Config, clientset *kubernetes.Clientset, selected *corev1.Pod, container string, command []string, stdin io.Reader, stdout, stderr io.Writer, tty bool) error {
	request := clientset.CoreV1().RESTClient().Post().Resource("pods").Name(selected.Name).Namespace(selected.Namespace).SubResource("exec")
	terminal := term.TTY{In: stdin, Out: stdout}
	sizes, virtual := stdin.(interface{ NextSize() (uint16, uint16, bool) })
	tty = tty && (virtual || terminal.IsTerminalIn())
	request.VersionedParams(&corev1.PodExecOptions{Container: strings.TrimSpace(container), Command: command, Stdin: stdin != nil, Stdout: stdout != nil, Stderr: stderr != nil && !tty, TTY: tty}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(config, "POST", request.URL())
	if err != nil {
		return err
	}
	opts := remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: stderr, Tty: tty}
	if !tty {
		return executor.StreamWithContext(ctx, opts)
	}
	if virtual {
		opts.Stderr = nil
		opts.TerminalSizeQueue = virtualSizes{sizes.NextSize}
		return executor.StreamWithContext(ctx, opts)
	}
	terminal.Raw = true
	opts.Stderr = nil
	if q := terminal.MonitorSize(terminal.GetSize()); q != nil {
		opts.TerminalSizeQueue = remoteSizes{q}
	}
	return terminal.Safe(func() error { return executor.StreamWithContext(ctx, opts) })
}

func preferredPod(pods *corev1.PodList) *corev1.Pod {
	sort.Slice(pods.Items, func(i, j int) bool { return pods.Items[i].Name < pods.Items[j].Name })
	var selected *corev1.Pod
	for i := range pods.Items {
		if pods.Items[i].Status.Phase == corev1.PodRunning {
			selected = &pods.Items[i]
			break
		}
	}
	if selected == nil && len(pods.Items) > 0 {
		selected = &pods.Items[0]
	}
	return selected
}

func namedServicePort(pods *corev1.PodList, name string) int {
	for _, pod := range pods.Items {
		for _, container := range pod.Spec.Containers {
			for _, p := range container.Ports {
				if p.Name == name && p.ContainerPort > 0 {
					return int(p.ContainerPort)
				}
			}
		}
	}
	return 0
}

type virtualSizes struct{ next func() (uint16, uint16, bool) }

func (q virtualSizes) Next() *remotecommand.TerminalSize {
	w, h, ok := q.next()
	if !ok {
		return nil
	}
	return &remotecommand.TerminalSize{Width: w, Height: h}
}
