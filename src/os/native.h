#ifndef TUNA_NATIVE_H
#define TUNA_NATIVE_H

#include "tuna/os.h"

#ifdef _WIN32
typedef void *tuna_handle;
#define TUNA_CLOSED ((void *)(intptr_t)-1)
#else
typedef int tuna_handle;
#define TUNA_CLOSED (-1)
#endif

#define TUNA_LOCK_NAME "tasks.lock"
#define TUNA_NONCE_SIZE 16
#define TUNA_TEMP_SIZE (sizeof(".tuna-") + TUNA_NONCE_SIZE * 2)

struct tuna_file {
    tuna_io_error *error;
    const char *path;
    const char *lock_path;
    const char *name;
    const char *parent;
    char temporary[TUNA_TEMP_SIZE];
    tuna_handle dir;
    tuna_handle lock;
    tuna_handle input;
    tuna_handle output;
    uint64_t size;
    size_t output_remaining;
    uint64_t volume;
    uint64_t identity;
    uint64_t temp_volume;
    uint64_t temp_identity;
    bool writing;
#ifdef _WIN32
    tuna_arena *arena;
    void *security_descriptor;
    wchar_t *wide_path;
    wchar_t *wide_lock;
    wchar_t *wide_temp;
    size_t prefix_size;
    bool readonly;
#else
    unsigned int mode;
#endif
};

static inline tuna_result tuna_io_fail(tuna_file *file, const char *operation,
                                      const char *path, unsigned long code) {
    if (file->error->operation == NULL) {
        file->error->operation = operation;
        file->error->path = path;
        file->error->code = code;
    }
    return TUNA_ERROR_IO;
}

tuna_result tuna_native_init(tuna_file *file, tuna_arena *arena);
tuna_result tuna_native_open(tuna_file *file);
tuna_result tuna_native_read(tuna_file *file, char *bytes, size_t count, size_t *received);
tuna_result tuna_native_close(tuna_file *file, tuna_handle *handle, const char *path);
tuna_result tuna_native_lock_open(tuna_file *file);
tuna_result tuna_native_lock_once(tuna_file *file, bool *acquired);
void tuna_native_metadata(tuna_file *file, const char *bytes, size_t count);
bool tuna_native_millis(uint64_t *millis);
void tuna_native_sleep(uint32_t millis);
#ifdef TUNA_TESTING
uint32_t tuna_fault_hold_ms(void);
#endif
unsigned long tuna_native_pid(void);
bool tuna_native_nonce(unsigned char nonce[TUNA_NONCE_SIZE]);
tuna_result tuna_native_create(tuna_file *file, bool *exists);
tuna_result tuna_native_mode(tuna_file *file);
tuna_result tuna_native_write(tuna_file *file, const char *bytes, size_t count);
tuna_result tuna_native_sync(tuna_file *file);
tuna_result tuna_native_rename(tuna_file *file);
tuna_result tuna_native_remove(tuna_file *file);
tuna_result tuna_native_dirsync(tuna_file *file);

#endif
