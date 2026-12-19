package main

/*
#cgo android LDFLAGS: -llog
#include <stdlib.h>
#include <android/log.h>
#include <stdbool.h>

static void log_info(const char* s) {
    __android_log_print(ANDROID_LOG_INFO, "libxray", "%s", s);
}
static void log_error(const char* s) {
    __android_log_print(ANDROID_LOG_ERROR, "libxray", "%s", s);
}

void XrayNotifyActive(void);
void XrayNotifyListening(void);
void XrayNotifyStopped(void);
*/
import "C"

import (
        "bytes"
        "encoding/json"
        "errors"
        "fmt"
        "os"
        "path/filepath"
        "runtime"
        "runtime/debug"
        "strings"
        "sync"
        "time"
        "unsafe"

        "github.com/xtls/xray-core/core"

        // Registers protocols and config loaders on older Xray versions.
        // Kept for compatibility with newer versions.
        _ "github.com/xtls/xray-core/main/distro/all"
)

const (
        rcOK          = 0
        rcReadConfig  = -1
        rcJSONSyntax  = -2
        rcLoadConfig  = -3
        rcNewInstance = -4
        rcStart       = -5
        rcEnvironment = -6
        rcPanic       = -7
        rcAlreadyLive = -8
)

// Serialize JNI start/stop operations. Kotlin coroutine cancellation alone
// cannot interrupt a native StartXray call already in progress.
var (
        instanceMu  sync.Mutex
        instance    *core.Instance
        instanceDir string
)

// --------------------------------------------------------------------
// Diagnostics: Android Logcat + the app's private error.log
// --------------------------------------------------------------------

func nativeLog(dataDir string, isError bool, format string, a ...any) {
        msg := fmt.Sprintf(format, a...)
        // Split multi-line messages so a panic stack is readable in Logcat.
        for _, line := range strings.Split(strings.TrimRight(msg, "\n"), "\n") {
                if isError {
                        clogErr("%s", line)
                } else {
                        clogInfo("%s", line)
                }
        }
        if dataDir == "" {
                return
        }
        logPath := filepath.Join(dataDir, "error.log")
        f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
        if err != nil {
                clogErr("Could not open native log %s: %v", logPath, err)
                return
        }
        defer f.Close()

        level := "INFO"
        if isError {
                level = "ERROR"
        }
        var b strings.Builder
        for _, line := range strings.Split(strings.TrimRight(msg, "\n"), "\n") {
                fmt.Fprintf(&b, "[native] %s %s %s\n", time.Now().Format("15:04:05.000"), level, line)
        }
        if _, err := f.WriteString(b.String()); err != nil {
                clogErr("Could not write native log: %v", err)
        }
}

func bootstrapInfo(dataDir string, format string, a ...any) {
        nativeLog(dataDir, false, format, a...)
}

func bootstrapErr(dataDir string, format string, a ...any) {
        nativeLog(dataDir, true, format, a...)
}

// Xray errors can wrap ordinary Go errors (including *net.OpError and
// *os.PathError). Do not stop walking the chain at the first non-Xray error.
// Also support joined errors and bound traversal in case of a broken chain.
func dumpChain(dataDir string, err error, depth int, remaining *int) {
        if err == nil || depth > 16 || *remaining <= 0 {
                return
        }
        *remaining = *remaining - 1
        bootstrapErr(dataDir, "cause[%d] %T: %v", depth, err, err)
        if joined, ok := err.(interface{ Unwrap() []error }); ok {
                for _, child := range joined.Unwrap() {
                        dumpChain(dataDir, child, depth+1, remaining)
                }
                return
        }
        dumpChain(dataDir, errors.Unwrap(err), depth+1, remaining)
}

func reportFailure(dataDir, stage string, rc int, err error) {
        bootstrapErr(dataDir, "FAILED stage=%s rc=%d: %v", stage, rc, err)
        remaining := 32
        dumpChain(dataDir, err, 0, &remaining)
}

func clogInfo(f string, a ...any) {
        msg := C.CString(fmt.Sprintf(f, a...))
        defer C.free(unsafe.Pointer(msg))
        C.log_info(msg)
}

func clogErr(f string, a ...any) {
        msg := C.CString(fmt.Sprintf(f, a...))
        defer C.free(unsafe.Pointer(msg))
        C.log_error(msg)
}

// Close a partially started instance without masking the original startup
// error if cleanup itself fails or panics.
func closeInstance(dataDir string, inst *core.Instance) (err error) {
        defer func() {
                if p := recover(); p != nil {
                        err = fmt.Errorf("Close panic: %v", p)
                        bootstrapErr(dataDir, "%v\n%s", err, debug.Stack())
                }
        }()
        return inst.Close()
}

// --------------------------------------------------------------------
// StartXray (exported to JNI)
// --------------------------------------------------------------------

//export StartXray
func StartXray(cfg *C.char) C.int {
        if cfg == nil {
                clogErr("StartXray: null configuration path")
                return rcReadConfig
        }
        return startXray(C.GoString(cfg))
}

func startXray(path string) (rc C.int) {
        instanceMu.Lock()
        defer instanceMu.Unlock()

        dataDir := filepath.Dir(path)
        stage := "bootstrap"
        startedAt := time.Now()
        var pending *core.Instance

        defer func() {
                if p := recover(); p != nil {
                        rc = rcPanic
                        bootstrapErr(dataDir, "FAILED stage=%s rc=%d: panic: %v\n%s", stage, rc, p, debug.Stack())
                }
                if rc != rcOK && pending != nil {
                        bootstrapInfo(dataDir, "Closing partially initialized instance")
                        if err := closeInstance(dataDir, pending); err != nil {
                                bootstrapErr(dataDir, "Startup cleanup failed: %v", err)
                                // Retain the handle so StopXray can retry cleanup. Do not
                                // allow a second instance to start over a possibly live one.
                                instance = pending
                                instanceDir = dataDir
                        } else {
                                bootstrapInfo(dataDir, "Startup cleanup completed")
                        }
                }
        }()

        bootstrapInfo(dataDir, "Wrapper diagnostics v2: Xray-core %s; Go %s; %s/%s; pid=%d", core.Version(), runtime.Version(), runtime.GOOS, runtime.GOARCH, os.Getpid())
        if info, ok := debug.ReadBuildInfo(); ok {
                for _, setting := range info.Settings {
                        if setting.Key == "vcs.revision" || setting.Key == "vcs.modified" {
                                bootstrapInfo(dataDir, "%s=%s", setting.Key, setting.Value)
                        }
                }
        }
        bootstrapInfo(dataDir, "Configuration: %s", path)

        if instance != nil {
                bootstrapErr(dataDir, "FAILED stage=bootstrap rc=%d: previous instance still exists; stop it first", rcAlreadyLive)
                return rcAlreadyLive
        }

        stage = "environment"
        // XRAY_LOCATION is retained from the original wrapper; the explicit
        // CONFIG and ASSET variables are the names recognized by Xray.
        for _, name := range []string{"XRAY_LOCATION", "XRAY_LOCATION_CONFIG", "XRAY_LOCATION_ASSET"} {
                if err := os.Setenv(name, dataDir); err != nil {
                        reportFailure(dataDir, stage, rcEnvironment, fmt.Errorf("set %s: %w", name, err))
                        return rcEnvironment
                }
        }
        bootstrapInfo(dataDir, "Asset directory: %s", dataDir)

        stage = "read-config"
        raw, err := os.ReadFile(path)
        if err != nil {
                reportFailure(dataDir, stage, rcReadConfig, err)
                return rcReadConfig
        }
        bootstrapInfo(dataDir, "Read configuration: %d bytes", len(raw))

        // Preserve the original strict JSON syntax validation, including rc=-2.
        stage = "json-syntax"
        var tmp any
        if err := json.Unmarshal(raw, &tmp); err != nil {
                reportFailure(dataDir, stage, rcJSONSyntax, err)
                return rcJSONSyntax
        }
        bootstrapInfo(dataDir, "JSON syntax OK")

        // StartInstance() is equivalent to the three calls below. Separating
        // them identifies whether parsing, construction or startup failed.
        stage = "core.LoadConfig"
        bootstrapInfo(dataDir, "Calling %s", stage)
        config, err := core.LoadConfig("json", bytes.NewReader(raw))
        if err != nil {
                reportFailure(dataDir, stage, rcLoadConfig, err)
                return rcLoadConfig
        }
        bootstrapInfo(dataDir, "%s OK", stage)

        stage = "core.New"
        bootstrapInfo(dataDir, "Calling %s", stage)
        pending, err = core.New(config)
        if err != nil {
                reportFailure(dataDir, stage, rcNewInstance, err)
                return rcNewInstance
        }
        bootstrapInfo(dataDir, "%s OK", stage)

        stage = "Instance.Start"
        bootstrapInfo(dataDir, "Calling %s", stage)
        if err := pending.Start(); err != nil {
                reportFailure(dataDir, stage, rcStart, err)
                return rcStart
        }
        bootstrapInfo(dataDir, "%s OK (%s)", stage, time.Since(startedAt).Round(time.Millisecond))

        stage = "notify-listening"
        C.XrayNotifyListening()
        instance = pending
        instanceDir = dataDir
        pending = nil
        bootstrapInfo(dataDir, "Xray-core started")
        return rcOK
}

// --------------------------------------------------------------------
// StopXray (exported to JNI)
// --------------------------------------------------------------------

//export StopXray
func StopXray() C.int {
        instanceMu.Lock()
        defer instanceMu.Unlock()

        if instance == nil {
                clogInfo("StopXray: not running")
                return -1
        }
        dataDir := instanceDir
        if err := closeInstance(dataDir, instance); err != nil {
                reportFailure(dataDir, "Instance.Close", -2, err)
                return -2
        }
        instance = nil
        instanceDir = ""
        C.XrayNotifyStopped()
        bootstrapInfo(dataDir, "Xray-core stopped")
        return 0
}

// required for -buildmode=c-shared
func main() {}