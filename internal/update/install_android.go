package update

/*
#include <jni.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

// Each function returns NULL or an error message the caller frees. They run
// inside fyne's RunNative, on a thread attached to the JVM; a local frame
// frees their references even when the thread stays attached.

static char *td_dup(const char *s) {
	char *r = malloc(strlen(s) + 1);
	if (r != NULL) strcpy(r, s);
	return r;
}

// td_exc turns a pending Java exception into a message and clears it.
static char *td_exc(JNIEnv *env, const char *what) {
	jthrowable t = (*env)->ExceptionOccurred(env);
	if (t == NULL) return td_dup(what);
	(*env)->ExceptionClear(env);
	jclass c = (*env)->GetObjectClass(env, t);
	jmethodID m = (*env)->GetMethodID(env, c, "toString", "()Ljava/lang/String;");
	jstring s = m ? (jstring)(*env)->CallObjectMethod(env, t, m) : NULL;
	if ((*env)->ExceptionCheck(env) || s == NULL) {
		(*env)->ExceptionClear(env);
		return td_dup(what);
	}
	const char *u = (*env)->GetStringUTFChars(env, s, NULL);
	size_t n = strlen(what) + strlen(u) + 3;
	char *r = malloc(n);
	if (r != NULL) {
		strcpy(r, what);
		strcat(r, ": ");
		strcat(r, u);
	}
	(*env)->ReleaseStringUTFChars(env, s, u);
	return r;
}

#define TD_CHECK(env, what) if ((*env)->ExceptionCheck(env)) { char *e_ = td_exc(env, what); (*env)->PopLocalFrame(env, NULL); return e_; }

static int td_sdk(JNIEnv *env) {
	jclass c = (*env)->FindClass(env, "android/os/Build$VERSION");
	if (c == NULL) { (*env)->ExceptionClear(env); return 0; }
	jfieldID f = (*env)->GetStaticFieldID(env, c, "SDK_INT", "I");
	if (f == NULL) { (*env)->ExceptionClear(env); return 0; }
	return (*env)->GetStaticIntField(env, c, f);
}

static jobject td_resolver(JNIEnv *env, jobject ctx) {
	jclass c = (*env)->GetObjectClass(env, ctx);
	jmethodID m = (*env)->GetMethodID(env, c, "getContentResolver", "()Landroid/content/ContentResolver;");
	return (*env)->CallObjectMethod(env, ctx, m);
}

// td_downloads is MediaStore.Downloads.EXTERNAL_CONTENT_URI (API 29).
static jobject td_downloads(JNIEnv *env) {
	jclass c = (*env)->FindClass(env, "android/provider/MediaStore$Downloads");
	if (c == NULL) return NULL;
	jfieldID f = (*env)->GetStaticFieldID(env, c, "EXTERNAL_CONTENT_URI", "Landroid/net/Uri;");
	if (f == NULL) return NULL;
	return (*env)->GetStaticObjectField(env, c, f);
}

static jobject td_values(JNIEnv *env) {
	jclass c = (*env)->FindClass(env, "android/content/ContentValues");
	return (*env)->NewObject(env, c, (*env)->GetMethodID(env, c, "<init>", "()V"));
}

static void td_put_str(JNIEnv *env, jobject cv, const char *k, const char *v) {
	if ((*env)->ExceptionCheck(env)) return; // the caller reports it
	jclass c = (*env)->GetObjectClass(env, cv);
	jmethodID m = (*env)->GetMethodID(env, c, "put", "(Ljava/lang/String;Ljava/lang/String;)V");
	(*env)->CallVoidMethod(env, cv, m, (*env)->NewStringUTF(env, k), (*env)->NewStringUTF(env, v));
}

static void td_put_int(JNIEnv *env, jobject cv, const char *k, int v) {
	if ((*env)->ExceptionCheck(env)) return; // the caller reports it
	jclass ic = (*env)->FindClass(env, "java/lang/Integer");
	jobject boxed = (*env)->CallStaticObjectMethod(env, ic,
		(*env)->GetStaticMethodID(env, ic, "valueOf", "(I)Ljava/lang/Integer;"), (jint)v);
	jclass c = (*env)->GetObjectClass(env, cv);
	jmethodID m = (*env)->GetMethodID(env, c, "put", "(Ljava/lang/String;Ljava/lang/Integer;)V");
	(*env)->CallVoidMethod(env, cv, m, (*env)->NewStringUTF(env, k), boxed);
}

static jobject td_parse(JNIEnv *env, const char *uri) {
	jclass c = (*env)->FindClass(env, "android/net/Uri");
	jmethodID m = (*env)->GetStaticMethodID(env, c, "parse", "(Ljava/lang/String;)Landroid/net/Uri;");
	return (*env)->CallStaticObjectMethod(env, c, m, (*env)->NewStringUTF(env, uri));
}

// td_create adds a pending file to Downloads and opens it for writing:
// *fd is a plain file descriptor that now belongs to the caller, *uri the
// entry's content URI (freed by the caller).
static char *td_create(uintptr_t envp, uintptr_t ctxp, const char *name, int *fd, char **uri) {
	JNIEnv *env = (JNIEnv *)envp;
	jobject ctx = (jobject)ctxp;
	if (td_sdk(env) < 29) return td_dup("Android 10 or later needed");
	if ((*env)->PushLocalFrame(env, 64) < 0) return td_exc(env, "JNI frame");

	jobject cr = td_resolver(env, ctx);
	TD_CHECK(env, "getContentResolver");
	jobject coll = td_downloads(env);
	TD_CHECK(env, "MediaStore.Downloads");
	jobject cv = td_values(env);
	td_put_str(env, cv, "_display_name", name);
	td_put_str(env, cv, "mime_type", "application/vnd.android.package-archive");
	td_put_int(env, cv, "is_pending", 1);
	TD_CHECK(env, "ContentValues");

	jclass crc = (*env)->GetObjectClass(env, cr);
	jobject u = (*env)->CallObjectMethod(env, cr,
		(*env)->GetMethodID(env, crc, "insert", "(Landroid/net/Uri;Landroid/content/ContentValues;)Landroid/net/Uri;"),
		coll, cv);
	TD_CHECK(env, "insert");
	if (u == NULL) { (*env)->PopLocalFrame(env, NULL); return td_dup("insert: no entry"); }

	jobject pfd = (*env)->CallObjectMethod(env, cr,
		(*env)->GetMethodID(env, crc, "openFileDescriptor", "(Landroid/net/Uri;Ljava/lang/String;)Landroid/os/ParcelFileDescriptor;"),
		u, (*env)->NewStringUTF(env, "w"));
	TD_CHECK(env, "openFileDescriptor");
	jclass pc = (*env)->GetObjectClass(env, pfd);
	*fd = (*env)->CallIntMethod(env, pfd, (*env)->GetMethodID(env, pc, "detachFd", "()I"));
	TD_CHECK(env, "detachFd");

	jclass uc = (*env)->GetObjectClass(env, u);
	jstring us = (jstring)(*env)->CallObjectMethod(env, u, (*env)->GetMethodID(env, uc, "toString", "()Ljava/lang/String;"));
	TD_CHECK(env, "Uri.toString");
	const char *uu = (*env)->GetStringUTFChars(env, us, NULL);
	*uri = td_dup(uu);
	(*env)->ReleaseStringUTFChars(env, us, uu);
	(*env)->PopLocalFrame(env, NULL);
	return NULL;
}

// td_install makes the written entry visible and starts the system
// installer on it. ACTION_INSTALL_PACKAGE goes straight to the installer;
// ACTION_VIEW could offer file managers as well.
static char *td_install(uintptr_t envp, uintptr_t ctxp, const char *uri) {
	JNIEnv *env = (JNIEnv *)envp;
	jobject ctx = (jobject)ctxp;
	if ((*env)->PushLocalFrame(env, 64) < 0) return td_exc(env, "JNI frame");

	jobject u = td_parse(env, uri);
	TD_CHECK(env, "Uri.parse");
	jobject cr = td_resolver(env, ctx);
	TD_CHECK(env, "getContentResolver");
	jobject cv = td_values(env);
	td_put_int(env, cv, "is_pending", 0);
	TD_CHECK(env, "ContentValues");
	jclass crc = (*env)->GetObjectClass(env, cr);
	(*env)->CallIntMethod(env, cr,
		(*env)->GetMethodID(env, crc, "update", "(Landroid/net/Uri;Landroid/content/ContentValues;Ljava/lang/String;[Ljava/lang/String;)I"),
		u, cv, NULL, NULL);
	TD_CHECK(env, "update");

	jclass ic = (*env)->FindClass(env, "android/content/Intent");
	jobject in = (*env)->NewObject(env, ic, (*env)->GetMethodID(env, ic, "<init>", "(Ljava/lang/String;)V"),
		(*env)->NewStringUTF(env, "android.intent.action.INSTALL_PACKAGE"));
	TD_CHECK(env, "Intent");
	(*env)->CallObjectMethod(env, in,
		(*env)->GetMethodID(env, ic, "setDataAndType", "(Landroid/net/Uri;Ljava/lang/String;)Landroid/content/Intent;"),
		u, (*env)->NewStringUTF(env, "application/vnd.android.package-archive"));
	// FLAG_GRANT_READ_URI_PERMISSION: the installer may read our entry.
	(*env)->CallObjectMethod(env, in, (*env)->GetMethodID(env, ic, "addFlags", "(I)Landroid/content/Intent;"), (jint)1);
	TD_CHECK(env, "Intent");

	jclass ac = (*env)->GetObjectClass(env, ctx);
	(*env)->CallVoidMethod(env, ctx, (*env)->GetMethodID(env, ac, "startActivity", "(Landroid/content/Intent;)V"), in);
	TD_CHECK(env, "startActivity");
	(*env)->PopLocalFrame(env, NULL);
	return NULL;
}

// td_delete removes entries: the one at uri, or with uri NULL every
// finished package this app put into Downloads. An app sees and deletes
// only its own entries there, so the pattern cannot hit a stranger's file.
static char *td_delete(uintptr_t envp, uintptr_t ctxp, const char *uri, const char *pattern) {
	JNIEnv *env = (JNIEnv *)envp;
	jobject ctx = (jobject)ctxp;
	if (td_sdk(env) < 29) return NULL;
	if ((*env)->PushLocalFrame(env, 64) < 0) return td_exc(env, "JNI frame");

	jobject cr = td_resolver(env, ctx);
	TD_CHECK(env, "getContentResolver");
	jobject target;
	jstring where = NULL;
	jobjectArray args = NULL;
	if (uri != NULL) {
		target = td_parse(env, uri);
	} else {
		target = td_downloads(env);
		where = (*env)->NewStringUTF(env, "_display_name LIKE ?");
		jclass sc = (*env)->FindClass(env, "java/lang/String");
		args = (*env)->NewObjectArray(env, 1, sc, (*env)->NewStringUTF(env, pattern));
	}
	TD_CHECK(env, "delete");
	jclass crc = (*env)->GetObjectClass(env, cr);
	(*env)->CallIntMethod(env, cr,
		(*env)->GetMethodID(env, crc, "delete", "(Landroid/net/Uri;Ljava/lang/String;[Ljava/lang/String;)I"),
		target, where, args);
	TD_CHECK(env, "delete");
	(*env)->PopLocalFrame(env, NULL);
	return NULL;
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"unsafe"

	"fyne.io/fyne/v2/driver"
)

// Supported says whether Install can work on this platform.
const Supported = true

// prefix starts the name of every package Install puts into Downloads;
// Cleanup finds them by it. MediaStore may add " (1)" to a taken name, so
// the pattern leaves the end open.
const prefix = "MultiPlayer-"

// Install downloads the package info names into the phone's Downloads and
// starts the system installer on it. It returns once the installer is
// started; Android then asks the user and replaces the running app. The
// entry is deleted by Cleanup on the next start.
func Install(ctx context.Context, info Info, base string, progress func(done, total int64)) error {
	u, err := info.URL(base)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%s%d.apk", prefix, info.Build)

	var fd C.int
	var curi *C.char
	err = jni(func(env, actx uintptr) *C.char {
		cname := C.CString(name)
		defer C.free(unsafe.Pointer(cname))
		return C.td_create(C.uintptr_t(env), C.uintptr_t(actx), cname, &fd, &curi)
	})
	if err != nil {
		return err
	}
	uri := C.GoString(curi)
	C.free(unsafe.Pointer(curi))

	err = write(ctx, int(fd), name, u.String(), progress)
	if err == nil {
		err = jni(func(env, actx uintptr) *C.char {
			c := C.CString(uri)
			defer C.free(unsafe.Pointer(c))
			return C.td_install(C.uintptr_t(env), C.uintptr_t(actx), c)
		})
	}
	if err != nil {
		// A half-written or unusable package must not stay behind.
		_ = jni(func(env, actx uintptr) *C.char {
			c := C.CString(uri)
			defer C.free(unsafe.Pointer(c))
			return C.td_delete(C.uintptr_t(env), C.uintptr_t(actx), c, nil)
		})
	}
	return err
}

func write(ctx context.Context, fd int, name, u string, progress func(done, total int64)) error {
	f := os.NewFile(uintptr(fd), name)
	if f == nil {
		return errors.New("no file descriptor")
	}
	err := Download(ctx, u, f, progress)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Cleanup deletes the packages Install left in Downloads. Call it when the
// app starts: by then an installer that read one has finished.
func Cleanup() error {
	return jni(func(env, actx uintptr) *C.char {
		p := C.CString(prefix + "%")
		defer C.free(unsafe.Pointer(p))
		return C.td_delete(C.uintptr_t(env), C.uintptr_t(actx), nil, p)
	})
}

// jni runs fn with the JNI environment and the activity, and turns its
// message into an error.
func jni(fn func(env, actx uintptr) *C.char) error {
	return driver.RunNative(func(c any) error {
		ac, ok := c.(*driver.AndroidContext)
		if !ok {
			return errors.New("no Android context")
		}
		msg := fn(ac.Env, ac.Ctx)
		if msg == nil {
			return nil
		}
		defer C.free(unsafe.Pointer(msg))
		return errors.New(C.GoString(msg))
	})
}
