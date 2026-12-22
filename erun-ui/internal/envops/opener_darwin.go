//go:build darwin && cgo

package envops

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit -framework Foundation
#include <stdlib.h>
#import <AppKit/AppKit.h>

static int erunOpenPath(const char *path, int reveal) {
 @autoreleasepool {
  NSString *value = [NSString stringWithUTF8String:path];
  if (!value) return 0;
  NSURL *url = [NSURL fileURLWithPath:value];
  if (reveal) {
   [[NSWorkspace sharedWorkspace] activateFileViewerSelectingURLs:@[url]];
   return 1;
  }
  return [[NSWorkspace sharedWorkspace] openURL:url];
 }
}
*/
import "C"

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"
)

func nativeHostOpen(executable string, args []string) (bool, error) {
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
