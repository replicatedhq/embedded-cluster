package openebs

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	ecv1beta1 "github.com/replicatedhq/embedded-cluster/kinds/apis/v1beta1"
	"github.com/replicatedhq/embedded-cluster/pkg/addons/openebs"
	"github.com/replicatedhq/embedded-cluster/tests/integration/util"
	"github.com/replicatedhq/embedded-cluster/tests/integration/util/kind"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// TestOpenEBS_DeletePVCRemovesPV checks that deleting a PVC removes its PV and
// its folder on the host. This catches the OpenEBS cleanup helper pod failing,
// which leaves PVs stuck in Released.
func TestOpenEBS_DeletePVCRemovesPV(t *testing.T) {
	util.SetupCtrlLogging(t)

	clusterName := util.GenerateClusterName(t)
	kindConfig := util.NewKindClusterConfig(t, clusterName, nil)

	dataDir := util.TempDirForHostMount(t, "data-dir-*")
	kindConfig.Nodes[0].ExtraMounts = append(kindConfig.Nodes[0].ExtraMounts, kind.Mount{
		HostPath:      dataDir,
		ContainerPath: "/custom",
	})
	kubeconfig := util.SetupKindClusterFromConfig(t, kindConfig)

	kcli := util.CtrlClient(t, kubeconfig)
	mcli := util.MetadataClient(t, kubeconfig)
	hcli := util.HelmClient(t, kubeconfig)

	domains := ecv1beta1.Domains{
		ProxyRegistryDomain: "proxy.replicated.com",
	}

	addon := &openebs.OpenEBS{
		OpenEBSDataDir: "/custom/openebs-local",
	}
	if err := addon.Install(t.Context(), t.Logf, kcli, mcli, hcli, domains, nil); err != nil {
		t.Fatalf("failed to install openebs: %v", err)
	}

	util.WaitForStorageClass(t, kubeconfig, "openebs-hostpath", 30*time.Second)

	createPodAndPVC(t, kubeconfig)

	pvc := &corev1.PersistentVolumeClaim{}
	err := kcli.Get(t.Context(), client.ObjectKey{Namespace: "default", Name: "task-pv-claim"}, pvc)
	require.NoError(t, err, "failed to get pvc")
	pvName := pvc.Spec.VolumeName
	require.NotEmpty(t, pvName, "pvc is not bound to a pv")

	pvDir := filepath.Join(dataDir, "openebs-local", pvName)
	_, err = os.Stat(pvDir)
	require.NoError(t, err, "pv folder not found on host")

	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "task-pv-pod"}}
	require.NoError(t, kcli.Delete(t.Context(), pod), "failed to delete pod")
	require.NoError(t, kcli.Delete(t.Context(), pvc), "failed to delete pvc")

	wait := 90 * time.Second
	// Stop 30s before the test binary's -test.timeout. That timeout panics,
	// which skips cleanup and hides this test's failure message.
	if d, ok := t.Deadline(); ok {
		wait = min(wait, time.Until(d)-30*time.Second)
	}
	// Fail clearly when earlier tests used up the time, instead of reporting
	// the pv as stuck without waiting for it.
	if wait <= 0 {
		t.Fatalf("no time left before the test timeout to wait for pv %s to be deleted", pvName)
	}

	// The provisioner runs a cleanup pod to remove the folder, then deletes the PV.
	deleted := assert.Eventually(t, func() bool {
		err := kcli.Get(t.Context(), client.ObjectKey{Name: pvName}, &corev1.PersistentVolume{})
		return k8serrors.IsNotFound(err)
	}, wait, 3*time.Second)
	if !deleted {
		pv := &corev1.PersistentVolume{}
		err := kcli.Get(t.Context(), client.ObjectKey{Name: pvName}, pv)
		if k8serrors.IsNotFound(err) {
			t.Fatalf("pv %s was deleted only after the %s timeout", pvName, wait)
		}
		require.NoError(t, err, "failed to get pv")
		// PVs are cluster scoped, so the namespace is ignored.
		t.Logf("describe pv:\n%s", util.K8sDescribe(t, kubeconfig, "default", "pv", pvName))
		t.Fatalf("pv %s still %s after deleting the pvc", pvName, pv.Status.Phase)
	}

	_, err = os.Stat(pvDir)
	require.ErrorIs(t, err, fs.ErrNotExist, "pv folder %s still exists on host", pvDir)
}
