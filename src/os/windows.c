#ifdef _WIN32

#ifndef _WIN32_WINNT
#define _WIN32_WINNT 0x0A00
#endif
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif

#include <windows.h>
#include <bcrypt.h>
#include <limits.h>
#include <stdio.h>
#include <wchar.h>

#include "native.h"
#include "tuna/fault.h"

#define TUNA_SHARE_ALL (FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE)
#define TUNA_WINDOWS_PATH_LIMIT 32767u

static tuna_result windows_failure(tuna_file *file, const char *operation, const char *path) {
    return tuna_io_fail(file, operation, path, GetLastError());
}

static wchar_t *wide_buffer(tuna_arena *arena, size_t count) {
    return tuna_arena_array(arena, count, sizeof(wchar_t));
}

/* Normalize relative components before enabling extended-length path syntax.
 * The Win32 extended namespace otherwise treats dots and slashes literally. */
static tuna_result full_path(tuna_file *file, tuna_arena *arena) {
    int length = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, file->path, -1, NULL, 0);
    if (length <= 0 || length > (int)TUNA_WINDOWS_PATH_LIMIT) {
        return tuna_io_fail(file, "invalid path", file->path, 0);
    }
    wchar_t *input = wide_buffer(arena, (size_t)length);
    if (input == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    if (MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, file->path, -1, input, length) != length) {
        return windows_failure(file, "decode path", file->path);
    }
    for (size_t i = 0; input[i] != L'\0'; ++i) {
        if (input[i] == L'/') {
            input[i] = L'\\';
        }
    }
    if (wcsncmp(input, L"\\\\.\\", 4) == 0) {
        return tuna_io_fail(file, "invalid device path", file->path, 0);
    }
    DWORD required = GetFullPathNameW(input, 0, NULL, NULL);
    if (required == 0 || required > TUNA_WINDOWS_PATH_LIMIT) {
        return tuna_io_fail(file, "invalid full path", file->path, 0);
    }
    wchar_t *buffer = wide_buffer(arena, (size_t)required + 8);
    if (buffer == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    wchar_t *absolute = buffer + 8;
    DWORD size = GetFullPathNameW(input, required, absolute, NULL);
    if (size == 0 || size >= required) {
        return windows_failure(file, "resolve path", file->path);
    }
    if (wcsncmp(absolute, L"\\\\?\\", 4) != 0) {
        if (wcsncmp(absolute, L"\\\\", 2) == 0) {
            absolute -= 6;
            memcpy(absolute, L"\\\\?\\UNC\\", 8 * sizeof(wchar_t));
        } else {
            absolute -= 4;
            memcpy(absolute, L"\\\\?\\", 4 * sizeof(wchar_t));
        }
    }
    if (wcslen(absolute) >= TUNA_WINDOWS_PATH_LIMIT) {
        return tuna_io_fail(file, "path too long", file->path, 0);
    }
    file->wide_path = absolute;
    return TUNA_OK;
}

/* Attribute-only access need not participate in share checks. Request
 * directory data access without delete sharing for the full transaction.
 * Subsequent accesses use the resolved directory, not the original alias. */
static tuna_result pin_parent(tuna_file *file, tuna_arena *arena) {
    wchar_t *slash = wcsrchr(file->wide_path, L'\\');
    if (slash == NULL || slash == file->wide_path || slash[1] == L'\0' ||
        wcschr(slash + 1, L':') != NULL) {
        return tuna_io_fail(file, "invalid tasks file", file->path, 0);
    }
    wchar_t *name = slash + 1;
    if (CompareStringOrdinal(name, -1, L"tasks.lock", -1, TRUE) == CSTR_EQUAL) {
        return tuna_io_fail(file, "invalid tasks file", file->path, 0);
    }
    wchar_t *end = slash[-1] == L':' ? name : slash;
    wchar_t saved = *end;
    *end = L'\0';
    file->dir = CreateFileW(file->wide_path, FILE_LIST_DIRECTORY | FILE_READ_ATTRIBUTES,
                            FILE_SHARE_READ | FILE_SHARE_WRITE, NULL, OPEN_EXISTING,
                            FILE_FLAG_BACKUP_SEMANTICS, NULL);
    *end = saved;
    if (file->dir == INVALID_HANDLE_VALUE) {
        return windows_failure(file, "open directory", file->parent);
    }
    DWORD required = GetFinalPathNameByHandleW(file->dir, NULL, 0, FILE_NAME_NORMALIZED | VOLUME_NAME_DOS);
    if (required == 0 || required > TUNA_WINDOWS_PATH_LIMIT) {
        return windows_failure(file, "resolve directory", file->parent);
    }
    size_t basename_size = wcslen(name) + 1;
    size_t room = basename_size > TUNA_TEMP_SIZE ? basename_size : TUNA_TEMP_SIZE;
    if ((size_t)required + room > TUNA_WINDOWS_PATH_LIMIT) {
        return tuna_io_fail(file, "path too long", file->path, 0);
    }
    wchar_t *target = wide_buffer(arena, (size_t)required + room);
    file->wide_lock = wide_buffer(arena, (size_t)required + sizeof(TUNA_LOCK_NAME));
    file->wide_temp = wide_buffer(arena, (size_t)required + TUNA_TEMP_SIZE);
    if (target == NULL || file->wide_lock == NULL || file->wide_temp == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    DWORD size = GetFinalPathNameByHandleW(file->dir, target, required, FILE_NAME_NORMALIZED | VOLUME_NAME_DOS);
    if (size == 0 || size >= required) {
        return windows_failure(file, "resolve directory", file->parent);
    }
    if (target[size - 1] != L'\\') {
        target[size++] = L'\\';
    }
    file->prefix_size = size;
    memcpy(file->wide_lock, target, size * sizeof(wchar_t));
    memcpy(file->wide_temp, target, size * sizeof(wchar_t));
    memcpy(file->wide_lock + size, L"tasks.lock", sizeof(L"tasks.lock"));
    memcpy(target + size, name, basename_size * sizeof(wchar_t));
    file->wide_path = target;
    return TUNA_OK;
}

tuna_result tuna_native_init(tuna_file *file, tuna_arena *arena) {
    file->arena = arena;
    tuna_result result = full_path(file, arena);
    return result == TUNA_OK && file->writing ? pin_parent(file, arena) : result;
}

bool tuna_native_millis(uint64_t *millis) {
    LARGE_INTEGER ticks;
    LARGE_INTEGER frequency;
    if (!QueryPerformanceFrequency(&frequency) || !QueryPerformanceCounter(&ticks) ||
        frequency.QuadPart <= 0 || ticks.QuadPart < 0) {
        return false;
    }
    uint64_t count = (uint64_t)ticks.QuadPart;
    uint64_t rate = (uint64_t)frequency.QuadPart;
    if (rate > UINT64_MAX / 1000 || count / rate >= UINT64_MAX / 1000) {
        return false;
    }
    *millis = count / rate * 1000 + (count % rate) * 1000 / rate;
    return true;
}

void tuna_native_sleep(uint32_t millis) {
    Sleep(millis);
}

unsigned long tuna_native_pid(void) {
    return GetCurrentProcessId();
}

bool tuna_os_utc(char stamp[TUNA_STAMP_SIZE], bool fractional) {
    FILETIME now;
    SYSTEMTIME utc;
    GetSystemTimePreciseAsFileTime(&now);
    if (!FileTimeToSystemTime(&now, &utc) || utc.wYear > 9999) {
        return false;
    }
    int length = snprintf(stamp, TUNA_STAMP_SIZE, "%04d-%02d-%02dT%02d:%02d:%02d",
                          (int)utc.wYear, (int)utc.wMonth, (int)utc.wDay, (int)utc.wHour,
                          (int)utc.wMinute, (int)utc.wSecond);
    if (length != 19) {
        return false;
    }
    if (fractional) {
        uint64_t ticks = ((uint64_t)now.dwHighDateTime << 32) | now.dwLowDateTime;
        unsigned long nanos = (unsigned long)((ticks % 10000000) * 100);
        return snprintf(stamp + 19, TUNA_STAMP_SIZE - 19, ".%09luZ", nanos) == 11;
    }
    stamp[19] = 'Z';
    stamp[20] = '\0';
    return true;
}

static bool retry(DWORD code, uint64_t start) {
    uint64_t now;
    if ((code != ERROR_ACCESS_DENIED && code != ERROR_SHARING_VIOLATION) ||
        !tuna_native_millis(&now) || now < start || now - start >= 1000) {
        return false;
    }
    uint32_t remaining = 1000u - (uint32_t)(now - start);
    tuna_native_sleep(remaining < 10 ? remaining : 10);
    return true;
}

static uint64_t file_index(const BY_HANDLE_FILE_INFORMATION *info) {
    return ((uint64_t)info->nFileIndexHigh << 32) | info->nFileIndexLow;
}

static bool regular(HANDLE handle, BY_HANDLE_FILE_INFORMATION *info, bool allow_links) {
    DWORD forbidden = FILE_ATTRIBUTE_DIRECTORY;
    if (!allow_links) {
        forbidden |= FILE_ATTRIBUTE_REPARSE_POINT;
    }
    return GetFileType(handle) == FILE_TYPE_DISK && GetFileInformationByHandle(handle, info) &&
           (info->dwFileAttributes & forbidden) == 0;
}

/* A move gives the target the permissions of the temporary. On volumes
 * with persistent ACLs use the current target's discretionary ACL at creation,
 * including its protection flags, rather than only inheriting the directory's. */
static tuna_result capture_permissions(tuna_file *file) {
    DWORD flags = 0;
    if (!GetVolumeInformationByHandleW(file->input, NULL, 0, NULL, NULL, &flags, NULL, 0)) {
        return windows_failure(file, "read volume information", file->path);
    }
    if ((flags & FILE_PERSISTENT_ACLS) == 0) {
        return TUNA_OK;
    }
    DWORD required = 0;
    if (GetKernelObjectSecurity(file->input, DACL_SECURITY_INFORMATION, NULL, 0, &required) ||
        GetLastError() != ERROR_INSUFFICIENT_BUFFER || required == 0) {
        return windows_failure(file, "measure file security descriptor", file->path);
    }
    file->security_descriptor = tuna_arena_alloc(file->arena, required);
    if (file->security_descriptor == NULL) {
        return TUNA_ERROR_MEMORY;
    }
    DWORD actual;
    if (!GetKernelObjectSecurity(file->input, DACL_SECURITY_INFORMATION, file->security_descriptor,
                                 required, &actual)) {
        return windows_failure(file, "read file security descriptor", file->path);
    }
    return TUNA_OK;
}

tuna_result tuna_native_open(tuna_file *file) {
    uint64_t start;
    if (!tuna_native_millis(&start)) {
        return tuna_io_fail(file, "monotonic clock", file->path, 0);
    }
    DWORD flags = FILE_FLAG_SEQUENTIAL_SCAN;
    if (file->writing) {
        flags |= FILE_FLAG_OPEN_REPARSE_POINT;
    }
    for (;;) {
        DWORD attrs = GetFileAttributesW(file->wide_path);
        if (attrs != INVALID_FILE_ATTRIBUTES) {
            if ((attrs & FILE_ATTRIBUTE_DIRECTORY) != 0 ||
                (file->writing && (attrs & FILE_ATTRIBUTE_REPARSE_POINT) != 0)) {
                return tuna_io_fail(file, "not a regular file:", file->path, 0);
            }
            file->input = CreateFileW(file->wide_path, GENERIC_READ, TUNA_SHARE_ALL,
                                      NULL, OPEN_EXISTING, flags, NULL);
            if (file->input != INVALID_HANDLE_VALUE) {
                break;
            }
        }
        DWORD code = GetLastError();
        if (!retry(code, start)) {
            return tuna_io_fail(file, "open", file->path, code);
        }
    }
    BY_HANDLE_FILE_INFORMATION info;
    if (!regular(file->input, &info, !file->writing)) {
        return tuna_io_fail(file, "not a regular file:", file->path, 0);
    }
    file->volume = info.dwVolumeSerialNumber;
    file->identity = file_index(&info);
    file->size = ((uint64_t)info.nFileSizeHigh << 32) | info.nFileSizeLow;
    file->readonly = (info.dwFileAttributes & FILE_ATTRIBUTE_READONLY) != 0;
    return file->writing && file->lock != TUNA_CLOSED ? capture_permissions(file) : TUNA_OK;
}

static DWORD chunk_size(size_t count) {
    return count > INT_MAX ? INT_MAX : (DWORD)count;
}

tuna_result tuna_native_read(tuna_file *file, char *bytes, size_t count, size_t *received) {
    DWORD actual;
    if (!ReadFile(file->input, bytes, chunk_size(count), &actual, NULL)) {
        return windows_failure(file, "read", file->path);
    }
    *received = (size_t)actual;
    return TUNA_OK;
}

tuna_result tuna_native_close(tuna_file *file, tuna_handle *handle, const char *path) {
    HANDLE value = *handle;
    *handle = TUNA_CLOSED;
    if (value != INVALID_HANDLE_VALUE && !CloseHandle(value)) {
        return windows_failure(file, "close", path);
    }
    return TUNA_OK;
}

static bool write_all(HANDLE handle, const char *bytes, size_t count) {
    while (count != 0) {
        DWORD written;
        if (!WriteFile(handle, bytes, chunk_size(count), &written, NULL) || written == 0) {
            return false;
        }
        count -= written;
        bytes += written;
    }
    return true;
}

/* The writer can split a UTF-8 sequence across calls. Keep up to three
 * trailing bytes when writing directly to an interactive console. */
static bool console_write(HANDLE handle, tuna_io_error *error, const char *bytes, size_t count) {
    while (count > 0) {
        char utf8[2048];
        wchar_t utf16[2048];
        size_t used = error->console_used;
        memcpy(utf8, error->console_tail, used);
        size_t chunk = count < sizeof(utf8) - used ? count : sizeof(utf8) - used;
        memcpy(utf8 + used, bytes, chunk);
        used += chunk;
        count -= chunk;
        bytes += chunk;
        size_t start = used - 1;
        while (start > 0 && ((unsigned char)utf8[start] & 0xc0) == 0x80) {
            --start;
        }
        unsigned char lead = (unsigned char)utf8[start];
        size_t width = lead < 0xc0 ? 1 : lead < 0xe0 ? 2 : lead < 0xf0 ? 3 : 4;
        error->console_used = 0;
        if (width > used - start) {
            error->console_used = used - start;
            memcpy(error->console_tail, utf8 + start, error->console_used);
            used = start;
        }
        if (used == 0) {
            continue;
        }
        int chars = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, utf8, (int)used, utf16, 2048);
        if (chars <= 0) {
            return false;
        }
        DWORD sent = 0;
        while (sent < (DWORD)chars) {
            DWORD written;
            if (!WriteConsoleW(handle, utf16 + sent, (DWORD)chars - sent, &written, NULL) || written == 0) {
                return false;
            }
            sent += written;
        }
    }
    return true;
}

tuna_result tuna_os_stdout(void *context, const char *bytes, size_t count) {
    tuna_io_error *error = context;
    HANDLE handle = GetStdHandle(STD_OUTPUT_HANDLE);
    DWORD mode;
    bool fault = TUNA_FAULT(TUNA_FAULT_STDOUT_WRITE);
    if (fault || !(GetConsoleMode(handle, &mode) ? console_write(handle, error, bytes, count)
                                                : write_all(handle, bytes, count))) {
        error->operation = "write stdout";
        error->code = fault ? 0 : GetLastError();
        return TUNA_ERROR_IO;
    }
    return TUNA_OK;
}

static bool lock_intact(tuna_file *file) {
    BY_HANDLE_FILE_INFORMATION info;
    return regular(file->lock, &info, false) && info.nNumberOfLinks == 1 &&
           (file->volume != info.dwVolumeSerialNumber || file->identity != file_index(&info));
}

tuna_result tuna_native_lock_open(tuna_file *file) {
    file->lock = CreateFileW(file->wide_lock, GENERIC_READ | GENERIC_WRITE,
                             FILE_SHARE_READ | FILE_SHARE_WRITE, NULL, OPEN_ALWAYS,
                             FILE_ATTRIBUTE_NORMAL | FILE_FLAG_OPEN_REPARSE_POINT, NULL);
    if (file->lock == INVALID_HANDLE_VALUE) {
        return windows_failure(file, "open", file->lock_path);
    }
    if (!lock_intact(file)) {
        return tuna_io_fail(file, "unsafe lock file", file->lock_path, 0);
    }
    return TUNA_OK;
}

tuna_result tuna_native_lock_once(tuna_file *file, bool *acquired) {
    /* Lock one byte at 2^32, outside the readable debug metadata. */
    OVERLAPPED range = {0};
    range.OffsetHigh = 1;
    if (!LockFileEx(file->lock, LOCKFILE_EXCLUSIVE_LOCK | LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &range)) {
        DWORD code = GetLastError();
        if (code != ERROR_LOCK_VIOLATION) {
            return tuna_io_fail(file, "lock", file->lock_path, code);
        }
        *acquired = false;
        return TUNA_OK;
    }
    if (!lock_intact(file)) {
        return tuna_io_fail(file, "lock file changed", file->lock_path, 0);
    }
    *acquired = true;
    return TUNA_OK;
}

void tuna_native_metadata(tuna_file *file, const char *bytes, size_t count) {
    LARGE_INTEGER zero;
    zero.QuadPart = 0;
    if (SetFilePointerEx(file->lock, zero, NULL, FILE_BEGIN) && SetEndOfFile(file->lock)) {
        (void)write_all(file->lock, bytes, count);
    }
}

bool tuna_native_nonce(unsigned char nonce[TUNA_NONCE_SIZE]) {
    return BCryptGenRandom(NULL, nonce, TUNA_NONCE_SIZE, BCRYPT_USE_SYSTEM_PREFERRED_RNG) == 0;
}

tuna_result tuna_native_create(tuna_file *file, bool *exists) {
    for (size_t i = 0; i < sizeof(file->temporary); ++i) {
        file->wide_temp[file->prefix_size + i] = (wchar_t)(unsigned char)file->temporary[i];
    }
    SECURITY_ATTRIBUTES security;
    security.nLength = (DWORD)sizeof(security);
    security.lpSecurityDescriptor = file->security_descriptor;
    security.bInheritHandle = FALSE;
    file->output = CreateFileW(file->wide_temp, GENERIC_WRITE | FILE_READ_ATTRIBUTES, 0,
                               &security, CREATE_NEW, FILE_ATTRIBUTE_NORMAL, NULL);
    if (file->output == INVALID_HANDLE_VALUE) {
        DWORD code = GetLastError();
        if (code == ERROR_FILE_EXISTS || code == ERROR_ALREADY_EXISTS) {
            *exists = true;
            return TUNA_OK;
        }
        return tuna_io_fail(file, "create temporary file", file->path, code);
    }
    BY_HANDLE_FILE_INFORMATION info;
    if (!regular(file->output, &info, false)) {
        tuna_result result = windows_failure(file, "stat temporary file", file->temporary);
        (void)tuna_native_close(file, &file->output, file->temporary);
        if (!DeleteFileW(file->wide_temp)) {
            fprintf(stderr, "cannot remove temporary file %s\n", file->temporary);
        }
        return result;
    }
    file->temp_volume = info.dwVolumeSerialNumber;
    file->temp_identity = file_index(&info);
    return TUNA_OK;
}

tuna_result tuna_native_mode(tuna_file *file) {
    /* Never strip read-only protection to force a replacement. */
    return file->readonly ? tuna_io_fail(file, "read-only file", file->path, ERROR_ACCESS_DENIED) : TUNA_OK;
}

tuna_result tuna_native_write(tuna_file *file, const char *bytes, size_t count) {
    return write_all(file->output, bytes, count) ? TUNA_OK : windows_failure(file, "write", file->temporary);
}

tuna_result tuna_native_sync(tuna_file *file) {
    return FlushFileBuffers(file->output) ? TUNA_OK : windows_failure(file, "sync", file->temporary);
}

static DWORD verify_identity(const wchar_t *path, uint64_t volume, uint64_t identity) {
    HANDLE handle = CreateFileW(path, FILE_READ_ATTRIBUTES, TUNA_SHARE_ALL, NULL,
                                OPEN_EXISTING, FILE_FLAG_OPEN_REPARSE_POINT, NULL);
    if (handle == INVALID_HANDLE_VALUE) {
        return GetLastError();
    }
    BY_HANDLE_FILE_INFORMATION info;
    bool same = regular(handle, &info, false) && info.dwVolumeSerialNumber == volume &&
                file_index(&info) == identity;
    if (!CloseHandle(handle)) {
        return GetLastError();
    }
    return same ? ERROR_SUCCESS : ERROR_INVALID_DATA;
}

tuna_result tuna_native_rename(tuna_file *file) {
    uint64_t start;
    if (!tuna_native_millis(&start)) {
        return tuna_io_fail(file, "monotonic clock", file->path, 0);
    }
    for (;;) {
        DWORD code = verify_identity(file->wide_path, file->volume, file->identity);
        if (code == ERROR_SUCCESS) {
            code = verify_identity(file->wide_temp, file->temp_volume, file->temp_identity);
        }
        if (code == ERROR_SUCCESS) {
            /* Same directory, no cross-volume fallback and no backup dance. */
            if (MoveFileExW(file->wide_temp, file->wide_path, MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH)) {
                return TUNA_OK;
            }
            code = GetLastError();
        }
        if (!retry(code, start)) {
            return tuna_io_fail(file, "rename", file->path, code);
        }
    }
}

tuna_result tuna_native_remove(tuna_file *file) {
    uint64_t start;
    bool timed = tuna_native_millis(&start);
    for (;;) {
        DWORD code = verify_identity(file->wide_temp, file->temp_volume, file->temp_identity);
        if (code == ERROR_SUCCESS) {
            if (DeleteFileW(file->wide_temp)) {
                return TUNA_OK;
            }
            code = GetLastError();
        }
        if (!timed || !retry(code, start)) {
            return TUNA_ERROR_IO;
        }
    }
}

tuna_result tuna_native_dirsync(tuna_file *file) {
    /* Win32 offers no portable directory fsync. The move requested write-through. */
    (void)file;
    return TUNA_OK;
}

#else
typedef int tuna_windows_unused;
#endif
