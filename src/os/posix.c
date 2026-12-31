#ifndef _WIN32

#if defined(__APPLE__) && !defined(_DARWIN_C_SOURCE)
#define _DARWIN_C_SOURCE
#elif !defined(__APPLE__) && !defined(_GNU_SOURCE)
#define _GNU_SOURCE
#endif

#include "native.h"

#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/file.h>
#ifdef __linux__
#include <sys/random.h>
#endif
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#include "tuna/fault.h"

static tuna_result posix_failure(tuna_file *file, const char *operation, const char *path) {
    return tuna_io_fail(file, operation, path, (unsigned long)errno);
}

tuna_result tuna_native_init(tuna_file *file, tuna_arena *arena) {
    (void)arena;
    if (file->writing) {
        /* Pin the directory for all operations, including cleanup and fsync. */
        file->dir = open(file->parent, O_RDONLY | O_DIRECTORY | O_CLOEXEC);
        if (file->dir < 0) {
            return posix_failure(file, "open directory", file->parent);
        }
    }
    return TUNA_OK;
}

tuna_result tuna_native_open(tuna_file *file) {
    int dir = file->writing ? file->dir : AT_FDCWD;
    const char *name = file->writing ? file->name : file->path;
    struct stat status;
    if (fstatat(dir, name, &status, file->writing ? AT_SYMLINK_NOFOLLOW : 0) != 0) {
        return posix_failure(file, "stat", file->path);
    }
    if (!S_ISREG(status.st_mode)) {
        return tuna_io_fail(file, "not a regular file:", file->path, 0);
    }
    int flags = O_RDONLY | O_CLOEXEC | O_NONBLOCK;
    file->input = openat(dir, name, file->writing ? flags | O_NOFOLLOW : flags);
    if (file->input < 0) {
        return posix_failure(file, "open", file->path);
    }
    if (fstat(file->input, &status) != 0) {
        return posix_failure(file, "fstat", file->path);
    }
    if (!S_ISREG(status.st_mode) || status.st_size < 0) {
        return tuna_io_fail(file, "not a regular file:", file->path, 0);
    }
    /* A replacement inherits the writer's ownership. Check both preflight
     * and the locked snapshot so another user's plan cannot change hands. */
    if (file->writing && status.st_uid != geteuid()) {
        return tuna_io_fail(file, "tasks file belongs to a different user", file->path, 0);
    }
    file->size = (uint64_t)status.st_size;
    file->volume = (uint64_t)status.st_dev;
    file->identity = (uint64_t)status.st_ino;
    file->mode = (unsigned int)(status.st_mode & 0777u);
    return TUNA_OK;
}

tuna_result tuna_native_read(tuna_file *file, char *bytes, size_t count, size_t *received) {
    ssize_t actual;
    do {
        actual = read(file->input, bytes, count > INT_MAX ? INT_MAX : count);
    } while (actual < 0 && errno == EINTR);
    if (actual < 0) {
        return posix_failure(file, "read", file->path);
    }
    *received = (size_t)actual;
    return TUNA_OK;
}

tuna_result tuna_native_close(tuna_file *file, tuna_handle *handle, const char *path) {
    int fd = *handle;
    *handle = TUNA_CLOSED;
    if (fd != TUNA_CLOSED && close(fd) != 0) {
        return posix_failure(file, "close", path);
    }
    return TUNA_OK;
}

static bool write_all(int fd, const char *bytes, size_t count) {
    while (count != 0) {
        ssize_t written = write(fd, bytes, count > INT_MAX ? INT_MAX : count);
        if (written < 0 && errno == EINTR) {
            continue;
        }
        if (written <= 0) {
            if (written == 0) {
                errno = EIO;
            }
            return false;
        }
        bytes += (size_t)written;
        count -= (size_t)written;
    }
    return true;
}

tuna_result tuna_os_stdout(void *context, const char *bytes, size_t count) {
    tuna_io_error *error = context;
    bool fault = TUNA_FAULT(TUNA_FAULT_STDOUT_WRITE);
    if (fault || !write_all(STDOUT_FILENO, bytes, count)) {
        error->operation = "write stdout";
        error->code = fault ? 0 : (unsigned long)errno;
        return TUNA_ERROR_IO;
    }
    return TUNA_OK;
}

bool tuna_native_millis(uint64_t *millis) {
    struct timespec now;
    if (clock_gettime(CLOCK_MONOTONIC, &now) != 0 || now.tv_sec < 0) {
        return false;
    }
    if ((uint64_t)now.tv_sec >= UINT64_MAX / 1000) {
        return false;
    }
    *millis = (uint64_t)now.tv_sec * 1000 + (uint64_t)now.tv_nsec / 1000000;
    return true;
}

void tuna_native_sleep(uint32_t millis) {
    struct timespec requested;
    requested.tv_sec = (time_t)(millis / 1000);
    requested.tv_nsec = (long)(millis % 1000) * 1000000L;
    while (nanosleep(&requested, &requested) != 0 && errno == EINTR) {
    }
}

unsigned long tuna_native_pid(void) {
    return (unsigned long)getpid();
}

bool tuna_os_utc(char stamp[TUNA_STAMP_SIZE], bool fractional) {
    struct timespec now;
    struct tm utc;
    if (clock_gettime(CLOCK_REALTIME, &now) != 0 || gmtime_r(&now.tv_sec, &utc) == NULL ||
        utc.tm_year < -1900 || utc.tm_year > 8099) {
        return false;
    }
    int size = snprintf(stamp, TUNA_STAMP_SIZE, "%04d-%02d-%02dT%02d:%02d:%02d",
                        utc.tm_year + 1900, utc.tm_mon + 1, utc.tm_mday,
                        utc.tm_hour, utc.tm_min, utc.tm_sec);
    if (size != 19) {
        return false;
    }
    if (fractional) {
        return snprintf(stamp + 19, TUNA_STAMP_SIZE - 19, ".%09ldZ", (long)now.tv_nsec) == 11;
    }
    stamp[19] = 'Z';
    stamp[20] = '\0';
    return true;
}

static bool matches(int dir, const char *name, uint64_t volume, uint64_t identity) {
    struct stat status;
    return fstatat(dir, name, &status, AT_SYMLINK_NOFOLLOW) == 0 && S_ISREG(status.st_mode) &&
           status.st_uid == geteuid() &&
           (uint64_t)status.st_dev == volume && (uint64_t)status.st_ino == identity;
}

static bool lock_intact(const tuna_file *file) {
    struct stat status;
    return fstat(file->lock, &status) == 0 && S_ISREG(status.st_mode) && status.st_nlink == 1 &&
           ((uint64_t)status.st_dev != file->volume || (uint64_t)status.st_ino != file->identity) &&
           matches(file->dir, TUNA_LOCK_NAME, (uint64_t)status.st_dev, (uint64_t)status.st_ino);
}

static int create_or_open_lock(int dir, int flags) {
#ifdef __APPLE__
    if (TUNA_FAULT(TUNA_FAULT_LOCK_ENOENT)) {
        errno = ENOENT;
        return -1;
    }
#endif
    return openat(dir, TUNA_LOCK_NAME, flags | O_CREAT, 0600);
}

tuna_result tuna_native_lock_open(tuna_file *file) {
    const int flags = O_RDWR | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK;
    file->lock = create_or_open_lock(file->dir, flags);
#ifdef __APPLE__
    /* Darwin can report ENOENT when another writer wins first creation.
     * Open its sentinel once, without creating or replacing anything. */
    if (file->lock < 0 && errno == ENOENT) {
        file->lock = openat(file->dir, TUNA_LOCK_NAME, flags);
    }
#endif
    if (file->lock < 0) {
        return posix_failure(file, "open", file->lock_path);
    }
    if (!lock_intact(file)) {
        return tuna_io_fail(file, "unsafe lock file", file->lock_path, 0);
    }
    return TUNA_OK;
}

tuna_result tuna_native_lock_once(tuna_file *file, bool *acquired) {
    if (flock(file->lock, LOCK_EX | LOCK_NB) != 0) {
        if (errno == EWOULDBLOCK || errno == EAGAIN || errno == EINTR) {
            *acquired = false;
            return TUNA_OK;
        }
        return posix_failure(file, "lock", file->lock_path);
    }
    if (!lock_intact(file)) {
        return tuna_io_fail(file, "lock file changed", file->lock_path, 0);
    }
    *acquired = true;
    return TUNA_OK;
}

void tuna_native_metadata(tuna_file *file, const char *bytes, size_t count) {
    if (ftruncate(file->lock, 0) == 0) {
        (void)write_all(file->lock, bytes, count);
    }
}

bool tuna_native_nonce(unsigned char nonce[TUNA_NONCE_SIZE]) {
#ifdef __APPLE__
    arc4random_buf(nonce, TUNA_NONCE_SIZE);
#else
    size_t done = 0;
    while (done < TUNA_NONCE_SIZE) {
        ssize_t n = getrandom(nonce + done, TUNA_NONCE_SIZE - done, 0);
        if (n < 0 && errno == EINTR) {
            continue;
        }
        if (n <= 0) {
            return false;
        }
        done += (size_t)n;
    }
#endif
    return true;
}

tuna_result tuna_native_create(tuna_file *file, bool *exists) {
    file->output = openat(file->dir, file->temporary,
                          O_WRONLY | O_CREAT | O_EXCL | O_CLOEXEC | O_NOFOLLOW, 0600);
    if (file->output < 0) {
        if (errno == EEXIST) {
            *exists = true;
            return TUNA_OK;
        }
        return posix_failure(file, "create temporary file", file->path);
    }
    struct stat status;
    if (fstat(file->output, &status) != 0) {
        tuna_result result = posix_failure(file, "stat temporary file", file->path);
        (void)tuna_native_close(file, &file->output, file->temporary);
        if (unlinkat(file->dir, file->temporary, 0) != 0) {
            fprintf(stderr, "cannot remove temporary file %s\n", file->temporary);
        }
        return result;
    }
    file->temp_volume = (uint64_t)status.st_dev;
    file->temp_identity = (uint64_t)status.st_ino;
    return TUNA_OK;
}

tuna_result tuna_native_mode(tuna_file *file) {
    if (fchmod(file->output, (mode_t)file->mode) != 0) {
        return posix_failure(file, "set temporary mode", file->temporary);
    }
    return TUNA_OK;
}

tuna_result tuna_native_write(tuna_file *file, const char *bytes, size_t count) {
    return write_all(file->output, bytes, count)
        ? TUNA_OK : posix_failure(file, "write", file->temporary);
}

static bool sync_fd(int fd) {
    int result;
    do {
        result = fsync(fd);
    } while (result < 0 && errno == EINTR);
    return result == 0;
}

tuna_result tuna_native_sync(tuna_file *file) {
#ifdef __APPLE__
    if (fcntl(file->output, F_FULLFSYNC) == 0) {
        return TUNA_OK;
    }
    if (errno != EINVAL && errno != ENOTSUP && errno != ENOTTY) {
        return posix_failure(file, "full sync", file->temporary);
    }
#endif
    return sync_fd(file->output) ? TUNA_OK : posix_failure(file, "sync", file->temporary);
}

tuna_result tuna_native_rename(tuna_file *file) {
    if (!lock_intact(file) || !matches(file->dir, file->name, file->volume, file->identity) ||
        !matches(file->dir, file->temporary, file->temp_volume, file->temp_identity)) {
        return tuna_io_fail(file, "rename refused after file identity change", file->path, 0);
    }
    if (renameat(file->dir, file->temporary, file->dir, file->name) != 0) {
        return posix_failure(file, "rename", file->path);
    }
    return TUNA_OK;
}

tuna_result tuna_native_remove(tuna_file *file) {
    if (!matches(file->dir, file->temporary, file->temp_volume, file->temp_identity)) {
        return TUNA_ERROR_IO;
    }
    return unlinkat(file->dir, file->temporary, 0) == 0 ? TUNA_OK : TUNA_ERROR_IO;
}

tuna_result tuna_native_dirsync(tuna_file *file) {
    return sync_fd(file->dir) ? TUNA_OK : posix_failure(file, "sync directory", file->parent);
}

#else
typedef int tuna_posix_unused;
#endif
