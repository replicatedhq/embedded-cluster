package preflights

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/replicatedhq/embedded-cluster/pkg/kubeutils"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	corev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/workqueue"
)

var errCgroupV1 = errors.New("running cgroup v1")

// CheckNodeCgroups checks every kubelet before the upgrade can change the cluster.
// Read the running hierarchy, since the OS and kernel alone cannot tell us which
// mode the administrator selected at boot.
func CheckNodeCgroups(ctx context.Context, k0sVersion string) error {
	required, err := k8sVersionRequiresCgroupV2(k0sVersion)
	if err != nil {
		return err
	}
	if !required {
		return nil
	}
	client, err := kubeutils.GetClientset()
	if err != nil {
		return fmt.Errorf("get Kubernetes client for cgroup check: %w", err)
	}
	return checkNodeCgroups(ctx, client.CoreV1())
}

func checkNodeCgroups(ctx context.Context, client corev1.CoreV1Interface) error {
	// Bound the list request separately. Each kubelet request has its own
	// timeout, so larger clusters can take longer to check.
	listCtx, cancel := context.WithTimeout(ctx, time.Minute)
	nodes, err := client.Nodes().List(listCtx, metav1.ListOptions{})
	cancel()
	if err != nil {
		return fmt.Errorf("list nodes for cgroup check: %w", err)
	}
	if len(nodes.Items) == 0 {
		return errors.New("cannot verify cgroup v2: no Kubernetes nodes found")
	}

	// Bound the load on the API server and report all affected nodes in one run.
	failures := make([]error, len(nodes.Items))
	workqueue.ParallelizeUntil(ctx, 5, len(nodes.Items), func(i int) {
		name := nodes.Items[i].Name
		version, err := nodeCgroupVersion(ctx, client.RESTClient(), name)
		if err != nil {
			failures[i] = fmt.Errorf("%s: could not verify cgroup v2: %w", name, err)
		} else if version == 1 {
			failures[i] = fmt.Errorf("%s: %w", name, errCgroupV1)
		}
	})
	err = errors.Join(append(failures, ctx.Err())...)
	if err == nil {
		return nil
	}
	if errors.Is(err, errCgroupV1) {
		return fmt.Errorf("Kubernetes 1.35 and later require cgroup v2 on every node:\n%w\n"+
			"On cgroup v1 nodes, enable cgroup v2 and reboot (for example, set systemd.unified_cgroup_hierarchy=1 on Enterprise Linux 8). "+
			"For kernels older than 4.5, upgrade the operating system before retrying", err)
	}
	return fmt.Errorf("cannot confirm cgroup v2 on every node. Check kubelet metrics access and retry the upgrade:\n%w", err)
}

func nodeCgroupVersion(ctx context.Context, client rest.Interface, name string) (int, error) {
	// A Ready node can temporarily have an unreachable kubelet during a restart.
	var version int
	var lastErr error
	backoff := wait.Backoff{Steps: 3, Duration: time.Second, Factor: 2}
	err := wait.ExponentialBackoffWithContext(ctx, backoff, func(ctx context.Context) (bool, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		body, err := client.Get().Resource("nodes").Name(name).SubResource("proxy", "metrics").
			SetHeader("Accept", "text/plain").MaxRetries(0).Stream(ctx)
		if err != nil {
			if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
				return false, err
			}
			lastErr = err
			return false, nil
		}
		defer body.Close()
		version, lastErr = parseCgroupVersion(body)
		return lastErr == nil, nil
	})
	if wait.Interrupted(err) && ctx.Err() == nil && lastErr != nil {
		return 0, lastErr
	}
	return version, err
}

// kubelet_cgroup_version is an unlabelled gauge. Require exactly one known
// sample. A missing metric must never silently allow an upgrade.
func parseCgroupVersion(r io.Reader) (int, error) {
	const metric = "kubelet_cgroup_version"
	scanner := bufio.NewScanner(r)
	var version int
	for scanner.Scan() {
		if !bytes.HasPrefix(scanner.Bytes(), []byte(metric)) {
			continue
		}
		fields := strings.Fields(scanner.Text())
		if fields[0] != metric {
			continue
		}
		if len(fields) != 2 || version != 0 || (fields[1] != "1" && fields[1] != "2") {
			return 0, fmt.Errorf("invalid or duplicate %s sample", metric)
		}
		if fields[1] == "1" {
			version = 1
		} else {
			version = 2
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, fmt.Errorf("read kubelet metrics: %w", err)
	}
	if version == 0 {
		return 0, fmt.Errorf("kubelet did not report %s", metric)
	}
	return version, nil
}
