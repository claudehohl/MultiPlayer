package main

/*
#include <jni.h>
#include <stdint.h>
#include <stdlib.h>

// Both go to the activity fyne hands out as its context (the NativeActivity
// itself, see fyne's android.c). checkSelfPermission and requestPermissions
// are Activity methods since API 23; on an older phone the method is missing
// and the permission was granted at install anyway.

static int mp_check(uintptr_t envp, uintptr_t ctx, const char *perm) {
	JNIEnv *env = (JNIEnv *)envp;
	jobject act = (jobject)ctx;
	jclass cls = (*env)->GetObjectClass(env, act);
	jmethodID m = (*env)->GetMethodID(env, cls, "checkSelfPermission", "(Ljava/lang/String;)I");
	if (m == NULL) {
		(*env)->ExceptionClear(env);
		(*env)->DeleteLocalRef(env, cls);
		return 0; // before API 23: granted on install
	}
	jstring s = (*env)->NewStringUTF(env, perm);
	jint r = (*env)->CallIntMethod(env, act, m, s);
	if ((*env)->ExceptionCheck(env)) {
		(*env)->ExceptionClear(env);
		r = -2;
	}
	(*env)->DeleteLocalRef(env, s);
	(*env)->DeleteLocalRef(env, cls);
	return r;
}

static int mp_request(uintptr_t envp, uintptr_t ctx, const char *perm) {
	JNIEnv *env = (JNIEnv *)envp;
	jobject act = (jobject)ctx;
	jclass cls = (*env)->GetObjectClass(env, act);
	jmethodID m = (*env)->GetMethodID(env, cls, "requestPermissions", "([Ljava/lang/String;I)V");
	if (m == NULL) {
		(*env)->ExceptionClear(env);
		(*env)->DeleteLocalRef(env, cls);
		return -1;
	}
	jclass str = (*env)->FindClass(env, "java/lang/String");
	jstring s = (*env)->NewStringUTF(env, perm);
	jobjectArray a = (*env)->NewObjectArray(env, 1, str, s);
	(*env)->CallVoidMethod(env, act, m, a, 1);
	int r = 0;
	if ((*env)->ExceptionCheck(env)) {
		(*env)->ExceptionClear(env);
		r = -2;
	}
	(*env)->DeleteLocalRef(env, a);
	(*env)->DeleteLocalRef(env, s);
	(*env)->DeleteLocalRef(env, str);
	(*env)->DeleteLocalRef(env, cls);
	return r;
}
*/
import "C"

import (
	"context"
	"log/slog"
	"time"
	"unsafe"

	"fyne.io/fyne/v2/driver"

	"multiplayer/internal/db"
	"multiplayer/internal/scan"
	"multiplayer/internal/source"
)

// readStorage is the permission to read the shared storage: /sdcard/Music
// and the like. The package targets API 29, where it is still the one to
// ask for; Android 13 shows it as access to music and audio. Without it a
// folder there lists, but none of the songs in it (Android 11 and later
// hide other apps' files), so a source found 0 songs.
//
// fyne package puts the permission into the manifest, but it is a runtime
// permission since Android 6: nobody gets it without the app asking. Fyne
// never asks, so the player does, through JNI.
const readStorage = "android.permission.READ_EXTERNAL_STORAGE"

// askForStorage asks for readStorage once the app is up, unless it was
// granted before. The answer arrives in the activity, which NativeActivity
// does not pass on, so the player looks every second for a while; once
// granted, the folder sources are scanned again, as they were scanned on
// start without it.
func askForStorage(ctx context.Context, d *db.DB, sc *scan.Scanner, log *slog.Logger) {
	if storageGranted(log) {
		return
	}
	// Asked from the very start, the dialog may come before the window.
	time.Sleep(2 * time.Second)
	if err := driver.RunNative(func(c any) error {
		a := c.(*driver.AndroidContext)
		p := C.CString(readStorage)
		defer C.free(unsafe.Pointer(p))
		if r := C.mp_request(C.uintptr_t(a.Env), C.uintptr_t(a.Ctx), p); r != 0 {
			log.Warn("cannot ask for the storage permission", "result", int(r))
		}
		return nil
	}); err != nil {
		log.Warn("cannot ask for the storage permission", "error", err)
		return
	}
	log.Info("asked for the storage permission")
	deadline := time.After(10 * time.Minute)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline:
			log.Info("storage permission not granted")
			return
		case <-tick.C:
		}
		if !storageGranted(log) {
			continue
		}
		log.Info("storage permission granted, scanning the folders again")
		srcs, err := d.Sources()
		if err != nil {
			return
		}
		for _, s := range srcs {
			if !source.IsPeer(s.URL) && !source.IsStream(s.URL) {
				sc.Start(ctx, s)
			}
		}
		return
	}
}

func storageGranted(log *slog.Logger) bool {
	granted := false
	err := driver.RunNative(func(c any) error {
		a := c.(*driver.AndroidContext)
		p := C.CString(readStorage)
		defer C.free(unsafe.Pointer(p))
		// PackageManager.PERMISSION_GRANTED is 0.
		granted = C.mp_check(C.uintptr_t(a.Env), C.uintptr_t(a.Ctx), p) == 0
		return nil
	})
	if err != nil {
		log.Warn("cannot check the storage permission", "error", err)
		return true // nothing to ask with either
	}
	return granted
}
