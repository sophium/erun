//go:build darwin && cgo

package hostopen

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit -framework Foundation
#include <stdlib.h>
#import <AppKit/AppKit.h>

static int erunOpenPath(const char *path, int reveal) {
 @autoreleasepool {
  NSString *value = [NSString stringWithUTF8String:path];
  if (!value) return 0;
  if (reveal == 2) {
   NSURL *browserURL = [NSURL URLWithString:value];
   return browserURL && [[NSWorkspace sharedWorkspace] openURL:browserURL];
  }
  NSURL *url = [NSURL fileURLWithPath:value];
  if (reveal) {
   [[NSWorkspace sharedWorkspace] activateFileViewerSelectingURLs:@[url]];
   return 1;
  }
  return [[NSWorkspace sharedWorkspace] openURL:url];
 }
}
// The synchronous API reports launch failure before the old app quits.
// A CLI caller has no main run loop for an async completion handler.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
static int erunLaunchBundle(const char *path, const char *json) {
 @autoreleasepool {
  NSString *value = [NSString stringWithUTF8String:path];
  if (!value) return 0;
  NSData *data = [[NSString stringWithUTF8String:json] dataUsingEncoding:NSUTF8StringEncoding];
  NSArray *args = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
  if (![args isKindOfClass:[NSArray class]]) return 0;
  NSDictionary *config = @{NSWorkspaceLaunchConfigurationArguments:args};
  return [[NSWorkspace sharedWorkspace] launchApplicationAtURL:[NSURL fileURLWithPath:value]
    options:NSWorkspaceLaunchNewInstance configuration:config error:NULL] != nil;
 }
}
static int erunOpenEditor(const char *app, const char *path) {
 @autoreleasepool {
  NSWorkspace *workspace = [NSWorkspace sharedWorkspace];
  NSString *name = [NSString stringWithUTF8String:app];
  NSString *file = [NSString stringWithUTF8String:path];
  if (!name || !file) return 0;
  if (file.length == 0) return [workspace launchApplication:name];
  return [workspace openFile:file withApplication:name];
 }
}
#pragma clang diagnostic pop
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"
)

func File(executable string, args []string) (bool, error) {
	if executable != "open" || !(len(args) == 1 || len(args) == 2 && args[0] == "-R") {
		return false, nil
	}
	target := args[len(args)-1]
	if target == "" || strings.IndexByte(target, 0) >= 0 {
		return true, fmt.Errorf("invalid file path")
	}
	path, err := filepath.Abs(target)
	if err != nil {
		return true, err
	}
	value := C.CString(path)
	defer C.free(unsafe.Pointer(value))
	if C.erunOpenPath(value, C.int(len(args)-1)) == 0 {
		return true, fmt.Errorf("NSWorkspace could not open %q", path)
	}
	return true, nil
}

func browser(raw string) (bool, error) {
	value := C.CString(raw)
	defer C.free(unsafe.Pointer(value))
	if C.erunOpenPath(value, 2) == 0 {
		return true, fmt.Errorf("NSWorkspace could not open the requested URL")
	}
	return true, nil
}

func launchBundle(path string, args []string) (bool, error) {
	if strings.IndexByte(path, 0) >= 0 {
		return true, fmt.Errorf("invalid bundle path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return true, err
	}
	encoded, err := json.Marshal(append([]string{}, args...))
	if err != nil {
		return true, err
	}
	target := C.CString(abs)
	defer C.free(unsafe.Pointer(target))
	argv := C.CString(string(encoded))
	defer C.free(unsafe.Pointer(argv))
	if C.erunLaunchBundle(target, argv) == 0 {
		return true, fmt.Errorf("NSWorkspace could not launch %q", abs)
	}
	return true, nil
}

func openEditor(name, path string) (bool, error) {
	if name == "" || strings.ContainsAny(name+path, "\x00") {
		return true, fmt.Errorf("invalid editor name or path")
	}
	app, file := C.CString(name), C.CString(path)
	defer C.free(unsafe.Pointer(app))
	defer C.free(unsafe.Pointer(file))
	if C.erunOpenEditor(app, file) == 0 {
		return true, fmt.Errorf("NSWorkspace could not open %q", name)
	}
	return true, nil
}
