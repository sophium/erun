//go:build darwin && cgo

package codesign

/*
#cgo LDFLAGS: -framework CoreFoundation -framework Security
#include <stdlib.h>
#include <Security/Security.h>

// Like codesign -d, inspect the signature without validating trust.
static int erunSignature(const char *path, size_t length) {
 CFURLRef url = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)path, length, false);
 if (!url) return -1;
 SecStaticCodeRef code = NULL;
 OSStatus status = SecStaticCodeCreateWithPath(url, kSecCSDefaultFlags, &code);
 CFRelease(url);
 if (status != errSecSuccess) return -1;
 CFDictionaryRef info = NULL;
 status = SecCodeCopySigningInformation(code, kSecCSDefaultFlags, &info);
 CFRelease(code);
 if (status != errSecSuccess || !info) return -1;
 int signedCode = CFDictionaryContainsKey(info, kSecCodeInfoIdentifier);
 CFRelease(info);
 return signedCode;
}

// The development identity lives in a dedicated file-based keychain.
// SecKeychain is deprecated but still provides that file-specific API.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
static void erunUnlock(const char *path, const char *password, size_t length) {
 SecKeychainRef keychain = NULL;
 if (SecKeychainOpen(path, &keychain) == errSecSuccess) {
  SecKeychainUnlock(keychain, (UInt32)length, password, true);
  CFRelease(keychain);
 }
}
#pragma clang diagnostic pop
*/
import "C"

import "unsafe"

func nativeSignature(path string) (signed, handled bool) {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	result := C.erunSignature(p, C.size_t(len(path)))
	return result == 1, result >= 0
}

// Unlocking is best effort. The signing attempt determines whether the
// identity is usable, and an unlock failure never replays the password.
func nativeUnlock(path string) bool {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	password := C.CString(LocalCodesignKeychainPassword)
	defer C.free(unsafe.Pointer(password))
	C.erunUnlock(p, password, C.size_t(len(LocalCodesignKeychainPassword)))
	return true
}
