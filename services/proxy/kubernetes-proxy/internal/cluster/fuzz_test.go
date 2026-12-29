package cluster

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/kubetarget"
)

// Whatever the cluster sends: no panic, and nothing that is not output comes out of it.
func FuzzShellFrame(f *testing.F) {
	for _, seed := range []string{"", "\x01", "\x01hello", "\x02oops", "\x03" + `{"status":"Success"}`, "\x03" + `{"status":"Failure","reason":"NonZeroExitCode"}`, "\x03" + `{"status":"Failure","reason":"InternalError","message":"unable to start container process"}`, "\x03" + `{"status":"Failure"}`, "\x03{", "\x04", "\xff\x00"} {
		f.Add(true, []byte(seed))
		f.Add(false, []byte(seed))
	}
	f.Fuzz(func(t *testing.T, binary bool, data []byte) {
		kind := websocket.MessageText
		if binary {
			kind = websocket.MessageBinary
		}
		output, end, err := readFrame(kind, data)
		var refusal *Refusal
		switch {
		case errors.As(err, &refusal):
			if data[0] != 3 || refusal.Code != CodeShell || output != nil {
				t.Fatalf("%q %t %v", output, end, err)
			}
		case err != nil:
			if !errors.Is(err, errFrame) || end || output != nil {
				t.Fatalf("%q %t %v", output, end, err)
			}
		case !binary || len(data) == 0 || data[0] != 1 && data[0] != 2 && data[0] != 3 || end != (data[0] == 3):
			t.Fatalf("%q was taken", data)
		case !end && string(output) != string(data[1:]):
			t.Fatalf("%q gave %q", data, output)
		}
	})
}

// Whatever pod the cluster describes: the verdict is a refusal of the list, or the pod that was asked
// for, running, and without a way to its node.
func FuzzPod(f *testing.F) {
	const pod = `{"kind":"Pod","metadata":{"name":"web-0","namespace":"shop","uid":"u"},"spec":{"serviceAccountName":"web","containers":[{"name":"app"`
	const running = `}]},"status":{"phase":"Running","containerStatuses":[{"name":"app","state":{"running":{}}}]}}`
	f.Add([]byte(pod + running))
	f.Add([]byte(pod + `,"securityContext":{"privileged":true}` + running))
	f.Add([]byte(pod + `,"volumeMounts":[{"name":"v"}]` + `}],"volumes":[{"name":"v","hostPath":{"path":"/"}}]},"status":{"phase":"Running"}}`))
	f.Add([]byte(`{"kind":"Pod","spec":{"hostPID":true}}`))
	target := kubetarget.Target{Namespace: "shop", Pod: "web-0", Container: "app"}
	f.Fuzz(func(t *testing.T, data []byte) {
		var object podObject
		if json.Unmarshal(data, &object) != nil {
			return
		}
		got, err := object.judge(target)
		var refusal *Refusal
		if err != nil && (!errors.As(err, &refusal) || refusal.Code == "" || got != Pod{}) {
			t.Fatalf("%+v %v", got, err)
		}
		if err == nil && (got.UID == "" || got.NodeAccess != "" || object.Spec.HostPID || object.Spec.HostNetwork || object.Status.Phase != "Running") {
			t.Fatalf("%s was taken", data)
		}
	})
}

// Whatever the cluster lists: what is offered carries the label, runs, and has no way to its node.
func FuzzPodList(f *testing.F) {
	const pod = `{"metadata":{"name":"web-0","namespace":"shop","uid":"u","labels":{"app":"web"}},"spec":{"containers":[{"name":"app"}]},"status":{"phase":"Running","containerStatuses":[{"name":"app","state":{"running":{}}}]}}`
	f.Add([]byte(`{"kind":"PodList","items":[` + pod + `]}`))
	f.Add([]byte(`{"kind":"PodList","items":[` + pod + `,` + pod + `]}`))
	f.Add([]byte(`{"kind":"PodList","items":[{"metadata":{"name":"../x"}}]}`))
	f.Add([]byte(`{"kind":"PodList","items":[]}`))
	target := kubetarget.Target{Namespace: "shop", PodSelector: "app=web", Container: "app"}
	f.Fuzz(func(t *testing.T, data []byte) {
		var list podList
		if json.Unmarshal(data, &list) != nil {
			return
		}
		offered, err := list.judge(target)
		var refusal *Refusal
		if (err == nil) != (len(offered) > 0) || err != nil && (!errors.As(err, &refusal) || refusal.Code == "") {
			t.Fatalf("%v %v", offered, err)
		}
		for name, uid := range offered {
			found := false
			for _, p := range list.Items {
				found = found || p.Metadata.Name == name && p.Metadata.UID == uid && uid != "" && p.Metadata.Labels["app"] == "web" && p.Metadata.Namespace == "shop" && p.Status.Phase == "Running" && !p.Spec.HostPID
			}
			if !found {
				t.Fatalf("%s offered %s", data, name)
			}
		}
	})
}

// Whatever rights the cluster lists: those that pass name nothing but pods, their shells and what an
// account asks about itself.
func FuzzRights(f *testing.F) {
	f.Add([]byte(`{"status":{"resourceRules":[{"verbs":["get"],"apiGroups":[""],"resources":["pods"]}],"nonResourceRules":[{"verbs":["get"],"nonResourceURLs":["/api/*"]}]}}`))
	f.Add([]byte(`{"status":{"resourceRules":[{"verbs":["*"],"apiGroups":["*"],"resources":["*"]}]}}`))
	f.Add([]byte(`{"status":{"nonResourceRules":[{"verbs":["get"],"nonResourceURLs":["*","/"]}],"incomplete":true}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		var review rulesReview
		if json.Unmarshal(data, &review) != nil || review.judge() != nil {
			return
		}
		for _, rule := range review.Status.ResourceRules {
			for _, verb := range rule.Verbs {
				for _, resource := range rule.Resources {
					for range rule.APIGroups {
						if verb == "*" || resource == "*" || resource == "secrets" || verb == "delete" {
							t.Fatalf("%s was taken", data)
						}
					}
				}
			}
		}
	})
}

// How a shell ended decides whether a program may remain: only an end the cluster is sure of counts.
func TestReadFrame_TheEndOfAShell(t *testing.T) {
	const lost = "kubernetes: shell_unavailable (the cluster lost the shell)"
	for message, want := range map[string]struct {
		end bool
		err string
	}{
		`{"status":"Success"}`: {true, ""},
		`{"status":"Failure","reason":"NonZeroExitCode","message":"command terminated with exit code 137"}`:                                                                    {true, ""},
		`{"status":"Failure","reason":"InternalError","message":"OCI runtime exec failed: exec failed: unable to start container process: exec: \"/bin/none\": no such file"}`: {true, "kubernetes: shell_unavailable"},
		`{"status":"Failure","reason":"InternalError","message":"error dialing backend: EOF"}`:                                                                                 {false, lost},
		`{"status":"Failure"}`: {false, lost},
		`{"status":"Gone"}`:    {false, errFrame.Error()},
	} {
		output, end, err := readFrame(websocket.MessageBinary, []byte("\x03"+message))
		said := ""
		if err != nil {
			said = err.Error()
		}
		if output != nil || end != want.end || said != want.err {
			t.Errorf("%s: %q end=%t %q", message, output, end, said)
		}
	}
}
