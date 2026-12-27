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
// These Security framework exports are absent from the public umbrella header.
extern const CFStringRef kSecCodeSignerIdentity;
extern OSStatus SecCodeSignerCreate(CFDictionaryRef, SecCSFlags, CFTypeRef *);
extern OSStatus SecCodeSignerAddSignature(CFTypeRef, SecStaticCodeRef, SecCSFlags);

static OSStatus erunSign(const char *path, size_t length, const char *keychainPath, const char *label) {
 CFURLRef url = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)path, length, false);
 if (!url) return errSecParam;
 SecStaticCodeRef code = NULL;
 OSStatus status = SecStaticCodeCreateWithPath(url, kSecCSDefaultFlags, &code);
 CFRelease(url);
 if (status != errSecSuccess) return status;
 CFTypeRef identity = NULL, signer = NULL;
 SecKeychainRef keychain = NULL;
 CFDictionaryRef params = NULL;
 if (*keychainPath) {
   status = SecKeychainOpen(keychainPath, &keychain);
   if (status != errSecSuccess) goto done;
   CFArrayRef search = CFArrayCreate(NULL, (const void **)&keychain, 1, &kCFTypeArrayCallBacks);
   CFStringRef name = CFStringCreateWithCString(NULL,label,kCFStringEncodingUTF8);
   const void *keys[] = {kSecClass,kSecMatchSearchList,kSecAttrLabel,kSecReturnRef,kSecUseAuthenticationUI};
   const void *values[] = {kSecClassIdentity,search,name,kCFBooleanTrue,kSecUseAuthenticationUIFail};
   CFDictionaryRef query = CFDictionaryCreate(NULL,keys,values,5,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
   status=SecItemCopyMatching(query,&identity);
   CFRelease(query);
   CFRelease(name);
   CFRelease(search);
   if (status != errSecSuccess) goto done;
 }
 const void *value = identity ? identity : kCFNull;
 params=CFDictionaryCreate(NULL,(const void **)&kSecCodeSignerIdentity,&value,1,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
 status=SecCodeSignerCreate(params,kSecCSDefaultFlags,&signer);
 if (status==errSecSuccess) status=SecCodeSignerAddSignature(signer,code,kSecCSDefaultFlags);
done:
 if (params) CFRelease(params);
 if (signer) CFRelease(signer);
 if (identity) CFRelease(identity);
 if (keychain) CFRelease(keychain);
 CFRelease(code);
 return status;
}
#pragma clang diagnostic pop
*/
import "C"

import (
	"fmt"
	"unsafe"
)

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

func nativeSign(path, keychain string) error {
	p, k, label := C.CString(path), C.CString(keychain), C.CString(LocalCodesignIdentity)
	defer C.free(unsafe.Pointer(p))
	defer C.free(unsafe.Pointer(k))
	defer C.free(unsafe.Pointer(label))
	if status := C.erunSign(p, C.size_t(len(path)), k, label); status != 0 {
		return fmt.Errorf("sign host artifact: Security framework status %d", int(status))
	}
	return nil
}
