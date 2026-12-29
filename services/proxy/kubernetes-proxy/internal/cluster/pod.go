package cluster

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/terminalstream"
)

type securityContext struct {
	Privileged     *bool  `json:"privileged"`
	ProcMount      string `json:"procMount"`
	Capabilities   struct{ Add []string }
	WindowsOptions struct{ HostProcess *bool }
}

type container struct {
	Name            string          `json:"name"`
	SecurityContext securityContext `json:"securityContext"`
	VolumeMounts    []struct {
		Name string `json:"name"`
	} `json:"volumeMounts"`
}

type podObject struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name              string            `json:"name"`
		Namespace         string            `json:"namespace"`
		UID               string            `json:"uid"`
		DeletionTimestamp *string           `json:"deletionTimestamp"`
		Labels            map[string]string `json:"labels"`
	} `json:"metadata"`
	Spec struct {
		ServiceAccountName    string          `json:"serviceAccountName"`
		HostPID               bool            `json:"hostPID"`
		HostIPC               bool            `json:"hostIPC"`
		HostNetwork           bool            `json:"hostNetwork"`
		ShareProcessNamespace bool            `json:"shareProcessNamespace"`
		SecurityContext       securityContext `json:"securityContext"`
		Containers            []container     `json:"containers"`
		InitContainers        []container     `json:"initContainers"`
		EphemeralContainers   []container     `json:"ephemeralContainers"`
		Volumes               []struct {
			Name     string `json:"name"`
			HostPath *struct {
				Path string `json:"path"`
			} `json:"hostPath"`
		} `json:"volumes"`
	} `json:"spec"`
	Status struct {
		Phase             string `json:"phase"`
		ContainerStatuses []struct {
			Name  string `json:"name"`
			State struct {
				Running *struct{} `json:"running"`
			} `json:"state"`
		} `json:"containerStatuses"`
	} `json:"status"`
}

// Pod is what the bastion says of the pod it opened a shell in.
type Pod struct {
	UID            string
	ServiceAccount string
	// NodeAccess is why its container reaches the node; empty when nothing says so.
	NodeAccess string
}

// ReadPod reads the pod of the account, and refuses one whose container is not running, or reaches its
// node without the account permitting it (ADR-0238 §10).
func (c *Client) ReadPod(ctx context.Context) (Pod, error) {
	var object podObject
	if c.target.Pod == "" {
		return Pod{}, &Refusal{Code: CodeNotChosen}
	}
	if err := c.ask(ctx, http.MethodGet, c.podPath(), nil, http.StatusOK, &object); err != nil {
		return Pod{}, err
	}
	pod, err := object.judge(c.target)
	if err == nil && c.chosen != "" && object.Metadata.UID != c.chosen {
		return Pod{}, &Refusal{Code: CodeReplaced}
	}
	return pod, err
}

// ListPods gives the names of the selected pods a shell can open in, sorted. cut: the namespace has more
// than were read. Those the account may not enter are left out; when only the node keeps them closed,
// the refusal says so.
func (c *Client) ListPods(ctx context.Context) (names []string, cut bool, err error) {
	query := url.Values{"labelSelector": {c.target.PodSelector}, "fieldSelector": {"status.phase=Running"}, "limit": {strconv.Itoa(terminalstream.MaxPods)}}
	var list podList
	path := "/api/v1/namespaces/" + url.PathEscape(c.target.Namespace) + "/pods?" + query.Encode()
	if err := c.ask(ctx, http.MethodGet, path, nil, http.StatusOK, &list); err != nil {
		return nil, false, err
	}
	offered, err := list.judge(c.target)
	if err != nil {
		return nil, false, err
	}
	c.offered = offered
	return slices.Sorted(maps.Keys(offered)), list.Metadata.Continue != "", nil
}

type podList struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Continue string `json:"continue"`
	} `json:"metadata"`
	Items []podObject `json:"items"`
}

// judge gives the identifiers of the pods to offer, by name.
func (list *podList) judge(selection kubetarget.Target) (map[string]string, error) {
	if list.Kind != "PodList" || len(list.Items) > terminalstream.MaxPods {
		return nil, &Refusal{Code: CodeAnswer, Detail: "not the list that was asked for"}
	}
	offered := map[string]string{}
	refused := &Refusal{Code: CodePod, Detail: "no pod of the selection runs this container"}
	for _, object := range list.Items {
		target := selection
		target.Pod = object.Metadata.Name
		if _, twice := offered[target.Pod]; twice || !terminalstream.IsPodName(target.Pod) {
			return nil, &Refusal{Code: CodeAnswer, Detail: "not the name of a pod"}
		}
		object.Kind = "Pod" // the items of a list do not say it
		_, err := object.judge(target)
		var why *Refusal
		switch {
		case err == nil:
			offered[target.Pod] = object.Metadata.UID
		case errors.As(err, &why) && why.Code == CodeNodeAccess:
			refused = why
		case errors.As(err, &why) && why.Code == CodePod:
		default:
			return nil, err
		}
	}
	if len(offered) == 0 {
		return nil, refused
	}
	return offered, nil
}

// Choose settles which pod of the last list the shell opens in: that one, and not another that would
// take its name. It returns the target with its pod.
func (c *Client) Choose(name string) (kubetarget.Target, error) {
	uid, ok := c.offered[name]
	if !ok {
		return kubetarget.Target{}, &Refusal{Code: CodeNotChosen, Detail: "not one of the pods offered"}
	}
	c.target.Pod, c.chosen = name, uid
	return c.target, nil
}

func (p *podObject) judge(target kubetarget.Target) (Pod, error) {
	unavailable := func(detail string) (Pod, error) { return Pod{}, &Refusal{Code: CodePod, Detail: detail} }
	if p.Kind != "Pod" || p.Metadata.Name != target.Pod || p.Metadata.Namespace != target.Namespace || p.Metadata.UID == "" {
		return Pod{}, &Refusal{Code: CodeAnswer, Detail: "not the pod that was asked for"}
	}
	if !target.Selects(p.Metadata.Labels) {
		return unavailable("the pod is not of the selection")
	}
	if p.Metadata.DeletionTimestamp != nil {
		return unavailable("the pod is being deleted")
	}
	if p.Status.Phase != "Running" {
		return unavailable("the pod is not running")
	}
	at := slices.IndexFunc(p.Spec.Containers, func(c container) bool { return c.Name == target.Container })
	if at < 0 {
		return unavailable("the pod has no such container")
	}
	running := false
	for _, s := range p.Status.ContainerStatuses {
		running = running || s.Name == target.Container && s.State.Running != nil
	}
	if !running {
		return unavailable("the container is not running")
	}
	pod := Pod{UID: printable(p.Metadata.UID), ServiceAccount: printable(p.Spec.ServiceAccountName), NodeAccess: p.nodeAccess(p.Spec.Containers[at])}
	if pod.NodeAccess != "" && !target.NodeAccess {
		return Pod{}, &Refusal{Code: CodeNodeAccess, Detail: pod.NodeAccess}
	}
	return pod, nil
}

// escapes are the capabilities that give the node, or its files.
var escapes = []string{"ALL", "SYS_ADMIN", "SYS_MODULE", "SYS_RAWIO", "DAC_READ_SEARCH"}

// nodeAccess says how the shell of in would reach the node, or "". Containers that share their
// processes see each other's files: the pod is then as open as the most open of them.
func (p *podObject) nodeAccess(in container) string {
	switch {
	case p.Spec.HostPID:
		return "hostPID"
	case p.Spec.HostIPC:
		return "hostIPC"
	case p.Spec.HostNetwork:
		return "hostNetwork"
	case isTrue(p.Spec.SecurityContext.WindowsOptions.HostProcess):
		return "hostProcess"
	}
	reached := []container{in}
	if p.Spec.ShareProcessNamespace {
		reached = slices.Concat(p.Spec.Containers, p.Spec.InitContainers, p.Spec.EphemeralContainers)
	}
	for _, c := range reached {
		s := c.SecurityContext
		if isTrue(s.Privileged) {
			return "privileged"
		}
		if isTrue(s.WindowsOptions.HostProcess) {
			return "hostProcess"
		}
		if s.ProcMount != "" && s.ProcMount != "Default" {
			return "procMount"
		}
		for _, capability := range s.Capabilities.Add {
			if name := strings.TrimPrefix(strings.ToUpper(capability), "CAP_"); slices.Contains(escapes, name) {
				return "capability " + name
			}
		}
		for _, mount := range c.VolumeMounts {
			for _, v := range p.Spec.Volumes {
				if v.HostPath != nil && v.Name == mount.Name {
					return "hostPath"
				}
			}
		}
	}
	return ""
}

func isTrue(b *bool) bool { return b != nil && *b }
