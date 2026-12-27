package main

/*
#cgo LDFLAGS: -framework ServiceManagement -framework Foundation
#import <Foundation/Foundation.h>
#import <ServiceManagement/ServiceManagement.h>
#include <stdlib.h>

// A detached child still belongs to the desktop's Dock coalition. Submit the
// transient supervisor directly to user launchd. SMAppService requires a
// bundled, registered service, whereas this job must disappear on idle exit.
static char *submitClaudeSupervisor(const char *binary, const char *label, const char *envJSON) {
	@autoreleasepool {
		NSData *data = [NSData dataWithBytes:envJSON length:strlen(envJSON)];
		NSDictionary *env = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
		if (!env) return strdup("invalid supervisor environment");
		NSDictionary *job = @{
			@"Label": @(label),
			@"ProgramArguments": @[@(binary), @"daemon", @"run", @"--origin", @"transient"],
			@"RunAtLoad": @YES, @"LaunchOnlyOnce": @YES,
			@"EnvironmentVariables": env,
			@"WorkingDirectory": env[@"HOME"]
		};
		CFErrorRef err = NULL;
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
		Boolean ok = SMJobSubmit(kSMDomainUserLaunchd, (__bridge CFDictionaryRef)job, NULL, &err);
#pragma clang diagnostic pop
		if (ok) return NULL;
		if (!err) return strdup("launchd rejected job");
		char *reason = strdup([(__bridge NSError *)err localizedDescription].UTF8String);
		CFRelease(err);
		return reason;
	}
}
*/
import "C"

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sync/singleflight"

	"github.com/sophium/erun/erun-ui/internal/commandtrace"
	"github.com/sophium/erun/erun-ui/internal/terminal"
)

var supervisorStart singleflight.Group

func (cli execClaudeAgentCLI) PrepareSupervisor(parent context.Context) error {
	_, err, _ := supervisorStart.Do("claude", func() (any, error) {
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		defer cancel()
		return nil, ensureSupervisor(ctx, func() ([]byte, error) {
			commandtrace.Command(terminal.DefaultAITool, "daemon", "status")
			return cli.run(ctx, "", "daemon", "status")
		}, submitSupervisor)
	})
	return err
}

func ensureSupervisor(ctx context.Context, status func() ([]byte, error), start func() error) error {
	out, err := status()
	var submitErr error
	if strings.HasPrefix(strings.TrimSpace(string(out)), "not running") {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Another desktop may win submission. Check readiness even if
		// launchd reports a duplicate label, without starting a second job.
		submitErr = start()
	} else if err != nil {
		return fmt.Errorf("check Claude supervisor: %w", err)
	}
	for err != nil || !strings.Contains(string(out), "control.sock: reachable") {
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for Claude supervisor: %w", errors.Join(ctx.Err(), submitErr))
		case <-time.After(150 * time.Millisecond):
			out, err = status()
		}
	}
	return nil
}

func submitSupervisor() error {
	path, err := exec.LookPath(terminal.DefaultAITool)
	if err != nil {
		return err
	}
	// Never publish the desktop environment or per-agent secrets to launchd.
	env := map[string]string{}
	for _, key := range []string{"HOME", "PATH", "USER", "LANG", "TMPDIR", "SHELL", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME"} {
		if value := os.Getenv(key); value != "" {
			env[key] = value
		}
	}
	if env["HOME"] == "" {
		return errors.New("missing HOME for Claude supervisor")
	}
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	label := fmt.Sprintf("com.sophium.erun.claude.%x", sha256.Sum256([]byte(env["HOME"]+"\x00"+env["CLAUDE_CONFIG_DIR"])))
	binary, name, config := C.CString(path), C.CString(label), C.CString(string(data))
	defer C.free(unsafe.Pointer(binary))
	defer C.free(unsafe.Pointer(name))
	defer C.free(unsafe.Pointer(config))
	commandtrace.Command(terminal.DefaultAITool, "daemon", "run", "--origin", "transient")
	if reason := C.submitClaudeSupervisor(binary, name, config); reason != nil {
		defer C.free(unsafe.Pointer(reason))
		return fmt.Errorf("submit Claude supervisor: %s", C.GoString(reason))
	}
	return nil
}
