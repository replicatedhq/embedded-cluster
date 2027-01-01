package docker

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type Cluster struct {
	Nodes []*Container

	t                      *testing.T
	supportBundleNodeIndex int
}

type ClusterInput struct {
	T                      *testing.T
	Nodes                  int
	Distro                 string
	LicensePath            string
	ECBinaryPath           string
	ECReleaseBuilderPath   string
	K0sDir                 string
	SupportBundleNodeIndex int
}

func NewCluster(in *ClusterInput) *Cluster {
	c := &Cluster{t: in.T, supportBundleNodeIndex: in.SupportBundleNodeIndex}

	c.Nodes = make([]*Container, in.Nodes)

	for i := range in.Nodes {
		node := NewNode(in, fmt.Sprintf("node%d", i))
		if i == 0 {
			node = node.WithPort("30003:30003")
		}
		c.Nodes[i] = node
	}

	c.Run()
	return c
}

func NewNode(in *ClusterInput, name string) *Container {
	c := NewContainer(in.T, name).
		WithImage(fmt.Sprintf("replicated/ec-distro:%s", in.Distro)).
		WithScripts().
		WithTroubleshootDir()
	if in.K0sDir != "" {
		in.T.Logf("using k0s dir %s", in.K0sDir)
		c = c.WithVolume(in.K0sDir)
	} else {
		in.T.Logf("using default k0s dir")
		c = c.WithVolume("/var/lib/embedded-cluster/k0s")
	}
	if in.ECBinaryPath != "" {
		in.T.Logf("using embedded cluster binary %s", in.ECBinaryPath)
		c = c.WithECBinary(in.ECBinaryPath)
	}
	if in.ECReleaseBuilderPath != "" {
		in.T.Logf("using embedded cluster release builder %s", in.ECReleaseBuilderPath)
		c = c.WithECReleaseBuilder(in.ECReleaseBuilderPath)
	}
	if in.LicensePath != "" {
		in.T.Logf("using license %s", in.LicensePath)
		c = c.WithLicense(in.LicensePath)
	}
	return c
}

func (c *Cluster) Run() {
	for _, node := range c.Nodes {
		node.Run()
	}

	c.WaitForReady()
}

func (c *Cluster) WaitForReady() {
	for i, node := range c.Nodes {
		c.t.Logf("waiting for node %d to be ready", i)
		node.WaitForSystemd()
		node.WaitForClockSync()
		c.t.Logf("node %d is ready", i)
	}
}

func (c *Cluster) Cleanup(envs ...map[string]string) {
	c.generateSupportBundle(envs...)
	c.copyPlaywrightReport()
	c.Destroy()
}

func (c *Cluster) Destroy() {
	for _, node := range c.Nodes {
		node.Destroy()
	}
}

func (c *Cluster) RunCommandOnNode(node int, line []string, envs ...map[string]string) (string, string, error) {
	stdout, stderr, err := c.Nodes[node].Exec(line, envs...)
	if err != nil {
		// check if this is a reset-installation command that resulted in exit code 143
		// as this is expected behavior when the node reboots and the connection is lost
		if strings.Contains(err.Error(), "143") && strings.Contains(strings.Join(line, " "), "reset-installation") {
			return stdout, stderr, nil
		}
	}
	return stdout, stderr, err
}

func (c *Cluster) SetupPlaywrightAndRunTest(testName string, args ...string) (string, string, error) {
	if err := c.SetupPlaywright(); err != nil {
		return "", "", fmt.Errorf("failed to setup playwright: %w", err)
	}
	return c.RunPlaywrightTest(testName, args...)
}

func (c *Cluster) SetupPlaywright(envs ...map[string]string) error {
	c.t.Logf("%s: bypassing kurl-proxy", time.Now().Format(time.RFC3339))
	_, stderr, err := c.RunCommandOnNode(0, []string{"bypass-kurl-proxy.sh"}, envs...)
	if err != nil {
		return fmt.Errorf("fail to bypass kurl-proxy: %v: %s", err, string(stderr))
	}

	return c.NPMInstallPlaywright()
}

// playwrightInstallTimeout bounds each host-side playwright install attempt.
// A stalled npm download must fail fast and visibly instead of silently
// consuming the test binary's timeout budget (observed on a CMX runner: a
// ~57m stall ended in the 70m go-test panic).
const playwrightInstallTimeout = 10 * time.Minute

// playwrightInstallKillGrace bounds how long the install wait may block on
// output pipes held open by orphaned npm/npx children after the context
// deadline has killed the shell, so the 10m deadline actually holds.
const playwrightInstallKillGrace = 10 * time.Second

func (c *Cluster) NPMInstallPlaywright() error {
	for attempt := 1; attempt <= 3; attempt++ {
		c.t.Logf("%s: installing playwright (attempt %d/3)", time.Now().Format(time.RFC3339), attempt)
		ctx, cancel := context.WithTimeout(context.Background(), playwrightInstallTimeout)
		cmd := exec.CommandContext(ctx, "sh", "-c", "cd playwright && npm ci && npx playwright install --with-deps")
		// Run the install in its own process group: the context deadline
		// otherwise kills only sh, leaving forked npm/npx children holding
		// the output pipes open (and running) past the deadline.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.WaitDelay = playwrightInstallKillGrace
		out, err := cmd.CombinedOutput()
		timedOut := ctx.Err() == context.DeadlineExceeded
		cancel()
		if err != nil && cmd.Process != nil {
			// Kill any orphaned npm/npx from this attempt so a retry cannot
			// race it over node_modules. ESRCH (empty group) is ignored.
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		if err == nil {
			return nil
		}
		if timedOut && attempt < 3 {
			c.t.Logf("playwright install attempt %d/3 timed out after %s, retrying", attempt, playwrightInstallTimeout)
			continue
		}
		return fmt.Errorf("fail to install playwright: %v: %s", err, string(out))
	}
	return fmt.Errorf("fail to install playwright: attempts exhausted")
}

func (c *Cluster) RunPlaywrightTest(testName string, args ...string) (string, string, error) {
	c.t.Logf("%s: running playwright test %s", time.Now().Format(time.RFC3339), testName)
	cmdArgs := []string{testName}
	cmdArgs = append(cmdArgs, args...)
	cmd := exec.Command("scripts/playwright.sh", cmdArgs...)
	cmd.Env = os.Environ()
	cmd.Env = append(cmd.Env, "BASE_URL=http://localhost:30003")
	cmd.Env = append(cmd.Env, "PLAYWRIGHT_DIR=./playwright")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		return stdout.String(), stderr.String(), err
	}
	return stdout.String(), stderr.String(), nil
}

func (c *Cluster) generateSupportBundle(envs ...map[string]string) {
	wg := sync.WaitGroup{}
	wg.Add(len(c.Nodes))

	for i := range c.Nodes {
		go func(i int, wg *sync.WaitGroup) {
			defer wg.Done()
			c.t.Logf("%s: generating host support bundle from node %d", time.Now().Format(time.RFC3339), i)
			if stdout, stderr, err := c.RunCommandOnNode(i, []string{"collect-support-bundle-host.sh"}, envs...); err != nil {
				c.t.Logf("stdout: %s", stdout)
				c.t.Logf("stderr: %s", stderr)
				c.t.Logf("fail to generate support from node %d bundle: %v", i, err)
				return
			}

			c.t.Logf("%s: copying host support bundle from node %d to local machine", time.Now().Format(time.RFC3339), i)
			src := fmt.Sprintf("%s:host.tar.gz", c.Nodes[i].GetName())
			dst := fmt.Sprintf("support-bundle-host-%d.tar.gz", i)
			if stdout, stderr, err := c.Nodes[i].CopyFile(src, dst); err != nil {
				c.t.Logf("stdout: %s", stdout)
				c.t.Logf("stderr: %s", stderr)
				c.t.Logf("fail to generate support bundle from node %d: %v", i, err)
				return
			}
		}(i, &wg)
	}

	node := c.Nodes[c.supportBundleNodeIndex]
	c.t.Logf("%s: generating cluster support bundle from node %d", time.Now().Format(time.RFC3339), c.supportBundleNodeIndex)
	if stdout, stderr, err := c.RunCommandOnNode(c.supportBundleNodeIndex, []string{"collect-support-bundle-cluster.sh"}, envs...); err != nil {
		c.t.Logf("stdout: %s", stdout)
		c.t.Logf("stderr: %s", stderr)
		c.t.Logf("fail to generate cluster support from node %d bundle: %v", c.supportBundleNodeIndex, err)
	} else {
		c.t.Logf("%s: copying cluster support bundle from node %d to local machine", time.Now().Format(time.RFC3339), c.supportBundleNodeIndex)
		src := fmt.Sprintf("%s:cluster.tar.gz", node.GetName())
		dst := "support-bundle-cluster.tar.gz"
		if stdout, stderr, err := node.CopyFile(src, dst); err != nil {
			c.t.Logf("stdout: %s", stdout)
			c.t.Logf("stderr: %s", stderr)
			c.t.Logf("fail to generate cluster support bundle from node 0: %v", err)
		}
	}

	wg.Wait()
}

func (c *Cluster) copyPlaywrightReport() {
	c.t.Logf("%s: compressing playwright report", time.Now().Format(time.RFC3339))
	cmd := exec.Command("tar", "-czf", "playwright-report.tar.gz", "-C", "./playwright/playwright-report", ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		c.t.Logf("fail to compress playwright report: %v: %s", err, string(out))
	}
}
