package podruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/runtimeresources"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/infra/activity/idlestatus"
	"github.com/sophium/erun/erun-common/infra/activity/idlestop"
)

const (
	runtimeMonitorInterval  = 30 * time.Second
	runtimeAIClientQuitWait = 20 * time.Second
)

func describeRuntimeEnvironmentMonitor(boot runtimeBoot) string {
	if !boot.hasTarget() {
		return ""
	}
	description := "sample resident activity every " + runtimeMonitorInterval.String()
	if boot.flag("ERUN_CLOUD_ENVIRONMENT") {
		description += " and stop the cloud host once the idle policy fires"
	}
	return description
}

// The sample is taken before the sleep so the first tick sets the CPU baseline. Auto-stop
// runs only for cloud-managed environments.
func startRuntimeEnvironmentMonitor(ctx core.Context, boot runtimeBoot, supervisor *runtimeSupervisor) error {
	dir := boot.path(".erun", boot.tenant(), boot.environment())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// idle-stop.log survives restarts; clear it so the desktop never shows a stale error.
	stopLog := filepath.Join(dir, "idle-stop.log")
	if err := os.WriteFile(stopLog, nil, 0o644); err != nil {
		return err
	}
	monitorLog := filepath.Join(dir, "idle-monitor.log")
	cloud := boot.flag("ERUN_CLOUD_ENVIRONMENT")
	supervisor.goLoop(func() bool {
		if supervisor.stopping() {
			return false
		}
		ctx.TraceCommand("", boot.erunPath, "activity", "sample", "--tenant", boot.tenant(), "--environment", boot.environment())
		if _, err := SampleActivity(boot.tenant(), boot.environment(), boot.procRoot, runtimeresources.DefaultCgroupRoot); err != nil {
			ctx.Info(fmt.Sprintf("activity sample failed: %v", err))
		}
		if !supervisor.sleep(runtimeMonitorInterval) {
			return false
		}
		if !cloud {
			return true
		}
		return !runtimeIdleStopTick(ctx, boot, supervisor, monitorLog, stopLog)
	})
	return nil
}

// runtimeIdleStopTick reports whether the host was stopped, which ends the monitor.
func runtimeIdleStopTick(ctx core.Context, boot runtimeBoot, supervisor *runtimeSupervisor, monitorLog, stopLog string) bool {
	var check bytes.Buffer
	if supervisor.stopping() {
		return false
	}
	ctx.TraceCommand("", boot.erunPath, "activity", "stop-ready", "--json", "--tenant", boot.tenant(), "--environment", boot.environment())
	status, err := idlestatus.ResolveStoredEnvironmentIdleStatus(config.ConfigStore{}, boot.tenant(), boot.environment(), time.Now())
	exitCode := 1
	var pending model.EnvironmentStopPending
	if err == nil {
		pending, err = CheckActivityStop(status, boot.tenant(), boot.environment(), "", &check)
		if err == nil {
			exitCode = 0
		}
	}
	logIdleCheck(monitorLog, exitCode, &check)
	if exitCode != 0 || supervisor.stopping() {
		return false
	}
	log, err := os.OpenFile(stopLog, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return false
	}
	defer func() { _ = log.Close() }()
	// Stop the host before quitting clients: a refused stop then destroys no client state,
	// and the next tick retries.
	ctx.TraceCommand("", "aws", "ec2", "stop-instances", "--region", boot.get("ERUN_CLOUD_REGION"), "--instance-ids", boot.get("ERUN_CLOUD_INSTANCE_ID"))
	if err := stopRuntimeCloudHost(boot, log); err != nil {
		_, _ = fmt.Fprintln(log, err)
		return false
	}
	// Fire clears the pending file. Retain the exact decision across the stop.
	ctx.TraceCommand("", boot.erunPath, "activity", "record-stop", "--tenant", boot.tenant(), "--environment", boot.environment(), "--source", "pod-monitor", "--state-stdin")
	entry := BuildStopHistoryEntry(time.Now().UTC(), idlestop.StopHistorySourcePodMonitor, "", "", pending, true)
	if err := idlestop.AppendStopHistoryEntry(boot.tenant(), boot.environment(), entry); err != nil {
		_, _ = fmt.Fprintln(log, err)
	} else if err := idlestop.ClearEnvironmentStopPending(boot.tenant(), boot.environment()); err != nil {
		_, _ = fmt.Fprintln(log, err)
	}
	quitRuntimeAIClients(boot.procRoot, log)
	return true
}

func appendRuntimeLog(path, line string) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = file.WriteString(line)
	_ = file.Close()
}

func stopRuntimeCloudHost(boot runtimeBoot, log io.Writer) error {
	region, instanceID := boot.get("ERUN_CLOUD_REGION"), boot.get("ERUN_CLOUD_INSTANCE_ID")
	if region == "" || instanceID == "" {
		return errors.New("cloud host region or instance id is not available; cannot stop cloud host")
	}
	call, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	config, err := awsconfig.LoadDefaultConfig(call, awsconfig.WithRegion(region), awsconfig.WithRetryMaxAttempts(5), awsconfig.WithRetryMode(aws.RetryModeStandard))
	if err != nil {
		return fmt.Errorf("load AWS credentials for host stop: %w", err)
	}
	client := ec2.NewFromConfig(config)
	_, err = client.StopInstances(call, &ec2.StopInstancesInput{InstanceIds: []string{instanceID}})
	if err != nil {
		return fmt.Errorf("stop cloud host %s: %w", instanceID, err)
	}
	_, _ = fmt.Fprintf(log, "requested stop for cloud host %s in %s through the EC2 API\n", instanceID, region)
	return nil
}

// Both AI clients run native binaries inside these npm packages, so the executable path
// identifies them whatever their process name.
var runtimeAIClientPackages = []string{"/@anthropic-ai/claude-code/", "/@openai/codex/"}

var runtimeAIClientNames = map[string]bool{"claude": true, "codex": true}

func isRuntimeAIClient(exe string, argv []string) bool {
	for _, pkg := range runtimeAIClientPackages {
		if strings.Contains(exe, pkg) {
			return true
		}
	}
	for i, arg := range argv {
		if i > 1 {
			break
		}
		if i == 1 && !strings.HasPrefix(filepath.Base(argv[0]), "node") {
			break
		}
		if runtimeAIClientNames[filepath.Base(arg)] {
			return true
		}
		for _, pkg := range runtimeAIClientPackages {
			if strings.Contains(arg, pkg) {
				return true
			}
		}
	}
	return false
}

func runtimeAIClientPIDs(procRoot string) []int {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	self := os.Getpid()
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == self {
			continue
		}
		dir := filepath.Join(procRoot, entry.Name())
		cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil || len(cmdline) == 0 {
			continue // a zombie has no command line and nothing left to quit
		}
		exe, _ := os.Readlink(filepath.Join(dir, "exe"))
		if isRuntimeAIClient(exe, strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// quitRuntimeAIClients lets the clients write session state before power-off, waiting up to 20s.
func quitRuntimeAIClients(procRoot string, log io.Writer) {
	pids := runtimeAIClientPIDs(procRoot)
	for _, pid := range pids {
		if process, err := os.FindProcess(pid); err == nil {
			_ = process.Signal(syscall.SIGTERM)
		}
	}
	if len(pids) > 0 {
		_, _ = fmt.Fprintf(log, "erun: asked %d AI client process(es) to quit before the host stops\n", len(pids))
	}
	deadline := time.Now().Add(runtimeAIClientQuitWait)
	for time.Now().Before(deadline) && len(runtimeAIClientPIDs(procRoot)) > 0 {
		time.Sleep(time.Second)
	}
	syncRuntimeFilesystems()
}

func logIdleCheck(monitorLog string, exitCode int, check *bytes.Buffer) {
	checkJSON := strings.TrimSpace(check.String())
	if !json.Valid([]byte(checkJSON)) {
		checkJSON = "null"
	}
	appendRuntimeLog(monitorLog, fmt.Sprintf("{\"ts\":%q,\"exit\":%d,\"check\":%s}\n", time.Now().UTC().Format("2006-01-02T15:04:05Z"), exitCode, checkJSON))
}
