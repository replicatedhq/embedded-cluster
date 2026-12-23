package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/replicatedhq/embedded-cluster/pkg/versions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
)

func TestUpgradeStopsBeforeCreatingInstallationOnCgroupV1(t *testing.T) {
	// This is the operator bundled with the target release.
	oldVersion := versions.K0sVersion
	versions.K0sVersion = "v1.35.0+k0s.0"
	t.Cleanup(func() { versions.K0sVersion = oldVersion })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method, "upgrade must not write to the cluster")
		switch r.URL.Path {
		case "/api/v1/nodes":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[{"metadata":{"name":"primary"}},{"metadata":{"name":"worker"}}]}`)
		case "/api/v1/nodes/primary/proxy/metrics":
			fmt.Fprintln(w, "kubelet_cgroup_version 2")
		case "/api/v1/nodes/worker/proxy/metrics":
			fmt.Fprintln(w, "kubelet_cgroup_version 1")
		default:
			t.Errorf("unexpected API request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	config := filepath.Join(dir, "kubeconfig")
	require.NoError(t, clientcmd.WriteToFile(api.Config{
		Clusters:       map[string]*api.Cluster{"test": {Server: server.URL}},
		Contexts:       map[string]*api.Context{"test": {Cluster: "test"}},
		CurrentContext: "test",
	}, config))
	t.Setenv("KUBECONFIG", config)
	path := filepath.Join(dir, "installation.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`apiVersion: embeddedcluster.replicated.com/v1beta1
kind: Installation
metadata:
  name: target
spec:
  config:
    version: 2.20.3+k8s-1.35
`), 0600))
	cmd := UpgradeCmd()
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--installation", path, "--local-artifact-mirror-image", "test"})
	require.ErrorContains(t, cmd.ExecuteContext(t.Context()), "worker: running cgroup v1")
}
