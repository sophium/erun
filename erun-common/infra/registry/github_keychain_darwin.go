//go:build darwin && cgo

package registry

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework Security
#include <Foundation/Foundation.h>
#include <Security/Security.h>
#include <stdlib.h>

// Background refresh must never display Keychain prompts.
static CFDataRef githubCredential(const char *user) {
 @autoreleasepool {
 NSDictionary *query = @{
 (id)kSecClass: (id)kSecClassGenericPassword,
 (id)kSecAttrService: @"gh:github.com",
 (id)kSecAttrAccount: [NSString stringWithUTF8String:user],
 (id)kSecMatchLimit: (id)kSecMatchLimitOne,
 (id)kSecReturnData: @YES,
 (id)kSecUseAuthenticationUI: (id)kSecUseAuthenticationUIFail
 };
 CFTypeRef result = NULL;
 if (SecItemCopyMatching((CFDictionaryRef)query,&result) != errSecSuccess) return NULL;
 return (CFDataRef)result;
 }
}
*/
import "C"

import (
	"encoding/base64"
	"strings"
	"unsafe"
)

func init() {
	readGitHubCredential = func(account string) string {
		name := C.CString(account)
		defer C.free(unsafe.Pointer(name))
		data := C.githubCredential(name)
		if data == 0 {
			return ""
		}
		defer C.CFRelease(C.CFTypeRef(data))
		value := C.GoStringN((*C.char)(unsafe.Pointer(C.CFDataGetBytePtr(data))), C.int(C.CFDataGetLength(data)))
		if encoded, ok := strings.CutPrefix(value, "go-keyring-base64:"); ok {
			raw, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return ""
			}
			return string(raw)
		}
		return strings.TrimPrefix(value, "go-keyring-plain:")
	}
}
