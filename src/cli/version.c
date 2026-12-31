#include "tuna/version.h"

#include "tuna/check.h"

#ifndef TUNA_VERSION
#define TUNA_VERSION "dev"
#endif
#ifndef TUNA_COMMIT
#define TUNA_COMMIT "unknown"
#endif

#if defined(_WIN32)
#define TUNA_SYSTEM "windows"
#elif defined(__APPLE__)
#define TUNA_SYSTEM "darwin"
#elif defined(__linux__)
#define TUNA_SYSTEM "linux"
#else
#error "Unsupported target system"
#endif

#if defined(__aarch64__) || defined(__arm64__) || defined(_M_ARM64)
#define TUNA_MACHINE "arm64"
#elif defined(__x86_64__) || defined(_M_X64)
#define TUNA_MACHINE "amd64"
#else
#error "Unsupported target architecture"
#endif

void tuna_write_version(tuna_writer *out) {
    tuna_slice version = tuna_trim_space(TUNA_SLICE(TUNA_VERSION));
    tuna_slice commit = tuna_trim_space(TUNA_SLICE(TUNA_COMMIT));
    tuna_write_text(out, "{\"version\":");
    tuna_write_string(out, version.len == 0 ? TUNA_SLICE("dev") : version);
    tuna_write_text(out, ",\"commit\":");
    tuna_write_string(out, commit.len == 0 ? TUNA_SLICE("unknown") : commit);
    tuna_write_text(out, ",\"platform\":\"" TUNA_SYSTEM "/" TUNA_MACHINE "\"}");
}
