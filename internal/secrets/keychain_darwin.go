package secrets

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <stdlib.h>

static CFMutableDictionaryRef tlQuery(const char *service, const char *account) {
	CFMutableDictionaryRef q = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFStringRef s = CFStringCreateWithCString(NULL, service, kCFStringEncodingUTF8);
	CFStringRef a = CFStringCreateWithCString(NULL, account, kCFStringEncodingUTF8);
	CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
	CFDictionarySetValue(q, kSecAttrService, s);
	CFDictionarySetValue(q, kSecAttrAccount, a);
	CFRelease(s); CFRelease(a);
	return q;
}

static OSStatus tlGet(const char *service, const char *account, char **out, int *outLen) {
	CFMutableDictionaryRef q = tlQuery(service, account);
	CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
	CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
	CFTypeRef result = NULL;
	OSStatus st = SecItemCopyMatching(q, &result);
	CFRelease(q);
	if (st != errSecSuccess) return st;
	CFDataRef data = (CFDataRef)result;
	*outLen = (int)CFDataGetLength(data);
	*out = malloc(*outLen);
	memcpy(*out, CFDataGetBytePtr(data), *outLen);
	CFRelease(result);
	return errSecSuccess;
}

static OSStatus tlSet(const char *service, const char *account, const char *value, int len) {
	CFDataRef data = CFDataCreate(NULL, (const UInt8 *)value, len);
	CFMutableDictionaryRef q = tlQuery(service, account);
	CFMutableDictionaryRef upd = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFDictionarySetValue(upd, kSecValueData, data);
	OSStatus st = SecItemUpdate(q, upd);
	if (st == errSecItemNotFound) {
		CFDictionarySetValue(q, kSecValueData, data);
		CFDictionarySetValue(q, kSecAttrAccessible, kSecAttrAccessibleWhenUnlockedThisDeviceOnly);
		st = SecItemAdd(q, NULL);
	}
	CFRelease(upd); CFRelease(q); CFRelease(data);
	return st;
}

static OSStatus tlDelete(const char *service, const char *account) {
	CFMutableDictionaryRef q = tlQuery(service, account);
	OSStatus st = SecItemDelete(q);
	CFRelease(q);
	return st;
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

const service = "Tonelab"

type keychain struct{}

func platformStore() Store { return keychain{} }

func (keychain) Get(name string) (string, error) {
	s, a := C.CString(service), C.CString(name)
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	var out *C.char
	var n C.int
	st := C.tlGet(s, a, &out, &n)
	if st == C.errSecItemNotFound {
		return "", ErrNotFound
	}
	if st != C.errSecSuccess {
		return "", fmt.Errorf("secrets: keychain read failed (OSStatus %d)", int(st))
	}
	defer C.free(unsafe.Pointer(out))
	return C.GoStringN(out, n), nil
}

func (keychain) Set(name, value string) error {
	s, a, v := C.CString(service), C.CString(name), C.CString(value)
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(v))
	if st := C.tlSet(s, a, v, C.int(len(value))); st != C.errSecSuccess {
		return fmt.Errorf("secrets: keychain write failed (OSStatus %d)", int(st))
	}
	return nil
}

func (keychain) Delete(name string) error {
	s, a := C.CString(service), C.CString(name)
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	st := C.tlDelete(s, a)
	if st != C.errSecSuccess && st != C.errSecItemNotFound {
		return fmt.Errorf("secrets: keychain delete failed (OSStatus %d)", int(st))
	}
	return nil
}
