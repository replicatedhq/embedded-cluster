package preflights

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
)

func TestParseCgroupVersion(t *testing.T) {
	const metric = "kubelet_cgroup_version"
	for _, tc := range []struct {
		name, metrics string
		want          int
	}{
		{"v1", "# HELP " + metric + " [ALPHA] cgroup version\n" + metric + " 1\n", 1},
		{"v2", "other_metric 1\n" + metric + " 2\n", 2},
		{"missing", "# TYPE " + metric + " gauge\n" + metric + "_other 2\n", 0},
		{"empty", metric, 0},
		{"malformed", metric + " 2 invalid", 0},
		{"unknown", metric + " 0", 0},
		{"duplicate", metric + " 1\n" + metric + " 2\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			version, err := parseCgroupVersion(strings.NewReader(tc.metrics))
			if tc.want == 0 {
				require.ErrorContains(t, err, metric)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.want, version)
			}
		})
	}
}

func TestCheckNodeCgroups(t *testing.T) {
	for _, tc := range []struct {
		name    string
		samples map[string]string
		want    []string
	}{
		{"all v2", map[string]string{"controller": "2", "worker": "2"}, nil},
		{"mixed", map[string]string{"controller": "2", "other-controller": "1", "worker": "1", "offline": "forbidden"},
			[]string{"other-controller: running cgroup v1", "worker: running cgroup v1", "offline: could not verify", "reboot", "older than 4.5"}},
		{"missing metric", map[string]string{"worker": "missing"}, []string{"worker: could not verify", "kubelet_cgroup_version"}},
		{"empty list", nil, []string{"no Kubernetes nodes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v1/nodes", func(w http.ResponseWriter, r *http.Request) {
				var items []string
				for name := range tc.samples {
					items = append(items, fmt.Sprintf(`{"metadata":{"name":%q}}`, name))
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"kind":"NodeList","apiVersion":"v1","items":[%s]}`, strings.Join(items, ","))
			})
			mux.HandleFunc("GET /api/v1/nodes/{node}/proxy/metrics", func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "text/plain", r.Header.Get("Accept"))
				switch value := tc.samples[r.PathValue("node")]; value {
				case "forbidden":
					http.Error(w, "forbidden", http.StatusForbidden)
				case "missing":
					fmt.Fprintln(w, "other_metric 2")
				default:
					fmt.Fprintln(w, "kubelet_cgroup_version", value)
				}
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			client, err := corev1.NewForConfig(&rest.Config{Host: server.URL})
			require.NoError(t, err)
			err = checkNodeCgroups(t.Context(), client)
			if len(tc.want) == 0 {
				require.NoError(t, err)
			}
			for _, msg := range tc.want {
				require.ErrorContains(t, err, msg)
			}
		})
	}
}

func TestNodeCgroupVersionRetriesUnavailableKubelet(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "restarting", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "kubelet_cgroup_version 2")
	}))
	defer server.Close()
	client, err := corev1.NewForConfig(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	version, err := nodeCgroupVersion(t.Context(), client.RESTClient(), "worker")
	require.NoError(t, err)
	assert.Equal(t, 2, version)
	assert.Equal(t, int32(2), calls.Load())
}

func TestCheckNodeCgroupsTarget(t *testing.T) {
	t.Setenv("KUBECONFIG", t.TempDir()+"/missing")
	require.NoError(t, CheckNodeCgroups(t.Context(), "v1.34.11+k0s.1"))
	require.Error(t, CheckNodeCgroups(t.Context(), "invalid"))
	require.Error(t, CheckNodeCgroups(t.Context(), "v1.35.0+k0s.0"))
}
