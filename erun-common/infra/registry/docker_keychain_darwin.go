//go:build darwin && cgo

package registry

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework Security -framework LocalAuthentication
#include <Foundation/Foundation.h>
#include <Security/Security.h>
#include <LocalAuthentication/LocalAuthentication.h>
#include <stdlib.h>

// Docker stores Internet passwords. Restrict interaction on this query only:
// changing the process-wide Keychain policy would affect unrelated operations.
typedef struct { OSStatus status; CFDataRef data; } DockerResult;
static DockerResult dockerCredential(const char *host, const char *path, int port, int http) {
 @autoreleasepool {
    LAContext *context = [[[LAContext alloc] init] autorelease];
    context.interactionNotAllowed = YES;
    NSMutableDictionary *query = [@{
        (id)kSecClass: (id)kSecClassInternetPassword,
        (id)kSecAttrServer: [NSString stringWithUTF8String:host],
        (id)kSecAttrProtocol: http ? (id)kSecAttrProtocolHTTP : (id)kSecAttrProtocolHTTPS,
        (id)kSecAttrAuthenticationType: (id)kSecAttrAuthenticationTypeDefault,
        (id)kSecMatchLimit: (id)kSecMatchLimitOne,
        (id)kSecReturnAttributes: @YES,
        (id)kSecReturnData: @YES,
        (id)kSecUseAuthenticationContext: context
    } mutableCopy];
    if (port) query[(id)kSecAttrPort] = @(port);
    if (*path) query[(id)kSecAttrPath] = [NSString stringWithUTF8String:path];
    CFTypeRef result = NULL;
    OSStatus status = SecItemCopyMatching((CFDictionaryRef)query, &result);
    [query release];
    if (status != errSecSuccess) return (DockerResult){status, NULL};
    NSDictionary *item = [(NSDictionary *)result autorelease];
    NSString *user = item[(id)kSecAttrAccount];
    NSString *secret = [[[NSString alloc] initWithData:item[(id)kSecValueData]
                                            encoding:NSUTF8StringEncoding] autorelease];
    if (!user || !secret) return (DockerResult){errSecDecode, NULL};
    NSData *data = [NSJSONSerialization dataWithJSONObject:@{@"Username": user, @"Secret": secret}
                                                   options:0 error:NULL];
    if (!data) return (DockerResult){errSecDecode, NULL};
    return (DockerResult){errSecSuccess, (CFDataRef)[data retain]};
 }
}
*/
import "C"

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/docker/docker-credential-helpers/registryurl"
)

func init() { readNativeDockerCredential = dockerKeychainLookup }

func dockerKeychainLookup(server string) ([]byte, error) {
	u, err := registryurl.Parse(server)
	if err != nil {
		return nil, err
	}
	if !utf8.ValidString(u.Hostname()+u.Path) || strings.ContainsRune(u.Hostname()+u.Path, 0) {
		return nil, fmt.Errorf("invalid Docker registry address")
	}
	var port uint64
	if u.Port() != "" {
		port, err = strconv.ParseUint(u.Port(), 10, 16)
		if err != nil {
			return nil, err
		}
	}
	var http C.int
	if u.Scheme == "http" {
		http = 1
	}
	host, path := C.CString(u.Hostname()), C.CString(u.Path)
	defer C.free(unsafe.Pointer(host))
	defer C.free(unsafe.Pointer(path))
	result := C.dockerCredential(host, path, C.int(port), http)
	switch result.status {
	case C.errSecInteractionNotAllowed, C.errSecAuthFailed, C.errSecUserCanceled:
		return nil, errCredentialInteraction
	case C.errSecSuccess:
		data := result.data
		defer C.CFRelease(C.CFTypeRef(data))
		return C.GoBytes(unsafe.Pointer(C.CFDataGetBytePtr(data)), C.int(C.CFDataGetLength(data))), nil
	default:
		return nil, fmt.Errorf("Docker Keychain lookup failed (%d)", result.status)
	}
}
