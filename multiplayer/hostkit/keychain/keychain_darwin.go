//go:build darwin && cgo

package keychain

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

static OSStatus query(const char *service, const char *name, int noninteractive, int default_only, int add, CFMutableDictionaryRef *out, SecKeychainRef *selected) {
 CFMutableDictionaryRef q=CFDictionaryCreateMutable(NULL,0,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
 if (!q) return errSecAllocate;
 CFStringRef svc=CFStringCreateWithCString(NULL,service,kCFStringEncodingUTF8);
 CFStringRef account=name ? CFStringCreateWithCString(NULL,name,kCFStringEncodingUTF8) : NULL;
 if (!svc || (name && !account)) { if(svc) CFRelease(svc); if(account) CFRelease(account); CFRelease(q); return errSecAllocate; }
 CFDictionarySetValue(q,kSecClass,kSecClassGenericPassword);
 CFDictionarySetValue(q,kSecAttrService,svc); CFRelease(svc);
 if (account) { CFDictionarySetValue(q,kSecAttrAccount,account); CFRelease(account); }
 if (noninteractive) CFDictionarySetValue(q,kSecUseAuthenticationUI,kSecUseAuthenticationUIFail);
 if (default_only) {
  SecKeychainRef keychain=NULL;
  OSStatus status=SecKeychainCopyDefault(&keychain);
  if(status!=errSecSuccess){ CFRelease(q); return status; }
  SecKeychainStatus flags=0;
  status=SecKeychainGetStatus(keychain,&flags);
  if(status==errSecSuccess && !(flags & kSecUnlockStateStatus)) status=errSecInteractionNotAllowed;
  if(status!=errSecSuccess){ CFRelease(keychain); CFRelease(q); return status; }
  if(add) CFDictionarySetValue(q,kSecUseKeychain,keychain);
  else {
   const void *one[]={keychain};
   CFArrayRef search=CFArrayCreate(NULL,one,1,&kCFTypeArrayCallBacks);
   if(!search){ CFRelease(keychain); CFRelease(q); return errSecAllocate; }
   CFDictionarySetValue(q,kSecMatchSearchList,search); CFRelease(search);
  }
  if(selected) *selected=(SecKeychainRef)CFRetain(keychain);
  CFRelease(keychain);
 }
 *out=q; return errSecSuccess;
}

static OSStatus load_item(const char *service,const char *name,int ni,int def,void **bytes,long *size) {
 CFMutableDictionaryRef q=NULL; OSStatus status=query(service,name,ni,def,0,&q,NULL);
 if(status!=errSecSuccess) return status;
 CFDataRef result=NULL;
 CFDictionarySetValue(q,kSecReturnData,kCFBooleanTrue);
 CFDictionarySetValue(q,kSecMatchLimit,kSecMatchLimitOne);
 status=SecItemCopyMatching(q,(CFTypeRef *)&result); CFRelease(q);
 if(status==errSecSuccess){
  if(!result || CFGetTypeID(result)!=CFDataGetTypeID() || CFDataGetLength(result)<=0 || CFDataGetLength(result)>(1<<20)) status=errSecDecode;
  else {
   *size=CFDataGetLength(result); *bytes=malloc(*size);
   if(!*bytes) status=errSecAllocate; else memcpy(*bytes,CFDataGetBytePtr(result),*size);
  }
 }
 if(result) CFRelease(result);
 return status;
}

static OSStatus add_item(const char *service,const char *name,int ni,int def,const void *bytes,long size) {
 CFMutableDictionaryRef q=NULL; OSStatus status=query(service,name,ni,def,1,&q,NULL);
 if(status!=errSecSuccess) return status;
 CFDataRef value=CFDataCreate(NULL,bytes,size);
 if(!value){ CFRelease(q); return errSecAllocate; }
 CFDictionarySetValue(q,kSecValueData,value);
 CFDictionarySetValue(q,kSecAttrAccessible,kSecAttrAccessibleWhenUnlockedThisDeviceOnly);
 status=SecItemAdd(q,NULL); CFRelease(value); CFRelease(q); return status;
}

static OSStatus save_item(const char *service,const char *name,int ni,int def,const void *bytes,long size) {
 CFMutableDictionaryRef q=NULL; SecKeychainRef selected=NULL;
 OSStatus status=query(service,name,ni,def,0,&q,&selected);
 if(status!=errSecSuccess) return status;
 CFDataRef value=CFDataCreate(NULL,bytes,size);
 CFMutableDictionaryRef data=CFDictionaryCreateMutable(NULL,0,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
 if(!value || !data){ if(value) CFRelease(value); if(data) CFRelease(data); if(selected) CFRelease(selected); CFRelease(q); return errSecAllocate; }
 CFDictionarySetValue(data,kSecValueData,value);
 status=SecItemUpdate(q,data);
 CFRelease(data); CFRelease(q);
 if(status==errSecItemNotFound) {
  if(selected) {
   q=NULL; status=query(service,name,ni,0,1,&q,NULL);
   if(status==errSecSuccess) {
    CFDictionarySetValue(q,kSecUseKeychain,selected);
    CFDictionarySetValue(q,kSecValueData,value);
    CFDictionarySetValue(q,kSecAttrAccessible,kSecAttrAccessibleWhenUnlockedThisDeviceOnly);
    status=SecItemAdd(q,NULL); CFRelease(q);
   }
  } else status=add_item(service,name,ni,def,bytes,size);
 }
 CFRelease(value); if(selected) CFRelease(selected);
 return status;
}

static OSStatus delete_item(const char *service,const char *name,int ni,int def) {
 CFMutableDictionaryRef q=NULL; OSStatus status=query(service,name,ni,def,0,&q,NULL);
 if(status!=errSecSuccess) return status;
 status=SecItemDelete(q); CFRelease(q); return status;
}

static OSStatus list_accounts(const char *service,int ni,int def,long limit,char **names,long *count) {
 CFMutableDictionaryRef q=NULL; SecKeychainRef selected=NULL;
 OSStatus status=query(service,NULL,ni,def,0,&q,&selected);
 if(status!=errSecSuccess) return status;
 CFDictionarySetValue(q,kSecReturnAttributes,kCFBooleanTrue);
 CFDictionarySetValue(q,kSecMatchLimit,kSecMatchLimitAll);
 CFTypeRef result=NULL; status=SecItemCopyMatching(q,&result); CFRelease(q);
 int missing=(status==errSecItemNotFound);
 if(missing) status=errSecSuccess;
 if(status!=errSecSuccess){ if(selected) CFRelease(selected); if(result) CFRelease(result); return status; }
 if(def){
  SecKeychainStatus flags=0;
  OSStatus check=SecKeychainGetStatus(selected,&flags);
  CFRelease(selected);
  if(check==errSecSuccess && !(flags & kSecUnlockStateStatus)) check=errSecInteractionNotAllowed;
  if(check!=errSecSuccess){ if(result) CFRelease(result); return check; }
 }
 if(!result) return missing ? errSecSuccess : errSecDecode;
 if(CFGetTypeID(result)!=CFArrayGetTypeID() || CFArrayGetCount(result)>limit){ CFRelease(result); return errSecDecode; }
 *count=CFArrayGetCount(result); *names=calloc(*count,513);
 if(*count && !*names){ CFRelease(result); return errSecAllocate; }
 for(long i=0;i<*count;i++) {
  CFTypeRef item=CFArrayGetValueAtIndex(result,i);
  if(!item || CFGetTypeID(item)!=CFDictionaryGetTypeID()){ status=errSecDecode; break; }
  CFTypeRef account=CFDictionaryGetValue(item,kSecAttrAccount);
  if(!account || CFGetTypeID(account)!=CFStringGetTypeID() || !CFStringGetCString(account,*names+i*513,513,kCFStringEncodingUTF8)){ status=errSecDecode; break; }
 }
 CFRelease(result);
 if(status!=errSecSuccess && *names){ free(*names); *names=NULL; }
 return status;
}
*/
import "C"

import "unsafe"

type nativeBackend struct{}

func platformBackend() backend { return nativeBackend{} }

func flags(options Options) (C.int, C.int) {
	var noninteractive, defaultOnly C.int
	if options.NonInteractive {
		noninteractive = 1
	}
	if options.DefaultOnly {
		defaultOnly = 1
	}
	return noninteractive, defaultOnly
}

func nativeError(status C.OSStatus) error {
	if status == C.errSecSuccess {
		return nil
	}
	return StatusError{Status: int32(status)}
}

func (nativeBackend) load(service, account string, options Options) ([]byte, error) {
	svc, name := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(svc))
	defer C.free(unsafe.Pointer(name))
	ni, def := flags(options)
	var data unsafe.Pointer
	var size C.long
	if err := nativeError(C.load_item(svc, name, ni, def, &data, &size)); err != nil {
		return nil, err
	}
	defer C.free(data)
	return C.GoBytes(data, C.int(size)), nil
}

func (nativeBackend) create(service, account string, value []byte, options Options) error {
	svc, name := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(svc))
	defer C.free(unsafe.Pointer(name))
	ni, def := flags(options)
	return nativeError(C.add_item(svc, name, ni, def, unsafe.Pointer(&value[0]), C.long(len(value))))
}

func (nativeBackend) save(service, account string, value []byte, options Options) error {
	svc, name := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(svc))
	defer C.free(unsafe.Pointer(name))
	ni, def := flags(options)
	return nativeError(C.save_item(svc, name, ni, def, unsafe.Pointer(&value[0]), C.long(len(value))))
}

func (nativeBackend) delete(service, account string, options Options) error {
	svc, name := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(svc))
	defer C.free(unsafe.Pointer(name))
	ni, def := flags(options)
	return nativeError(C.delete_item(svc, name, ni, def))
}

func (nativeBackend) accounts(service string, limit int, options Options) ([]string, error) {
	svc := C.CString(service)
	defer C.free(unsafe.Pointer(svc))
	ni, def := flags(options)
	var names *C.char
	var count C.long
	if err := nativeError(C.list_accounts(svc, ni, def, C.long(limit), &names, &count)); err != nil {
		return nil, err
	}
	if names != nil {
		defer C.free(unsafe.Pointer(names))
	}
	result := make([]string, 0, int(count))
	for i := 0; i < int(count); i++ {
		result = append(result, C.GoString((*C.char)(unsafe.Add(unsafe.Pointer(names), i*513))))
	}
	return result, nil
}
