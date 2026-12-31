#include "tuna/spec.h"

#include "options.h"
#include "tuna/check.h"

typedef struct spec_header {
    tuna_slice expected;
    bool approved;
    bool matches;
    bool invalid;
} spec_header;

static tuna_slice after(tuna_slice line, tuna_slice prefix) {
    return tuna_trim_space(tuna_slice_make(line.ptr + prefix.len, line.len - prefix.len));
}

static bool header_line(void *context, tuna_slice line) {
    spec_header *header = context;
    line = tuna_trim_space(line);
    if (tuna_slice_has_prefix(line, TUNA_SLICE("## "))) {
        return false;
    }
    if (!tuna_valid_utf8(line)) {
        header->invalid = true;
        return false;
    }
    const tuna_slice status = TUNA_SLICE("- **Status:**");
    const tuna_slice id = TUNA_SLICE("- **ID:**");
    if (tuna_slice_has_prefix(line, status)) {
        tuna_slice value = after(line, status);
        if (value.len >= 2 && value.ptr[0] == '\x60' && value.ptr[value.len - 1] == '\x60') {
            value = tuna_slice_make(value.ptr + 1, value.len - 2);
        }
        header->approved = tuna_slice_equal(value, TUNA_SLICE("APPROVED"));
    } else if (tuna_slice_has_prefix(line, id)) {
        header->matches = tuna_slice_equal(after(line, id), header->expected);
    }
    return true;
}

tuna_result tuna_spec_check(tuna_arena *arena, const char *path, const tuna_plan *plan,
                            tuna_errors *errors, tuna_io_error *error) {
    spec_header header = {0};
    header.expected = tuna_spec_id(plan);
    tuna_result result = tuna_os_scan(arena, path, header_line, &header, error);
    if (result != TUNA_OK) {
        return result;
    }
    if (header.invalid) {
        error->operation = "invalid UTF-8 in header";
        error->path = path;
        return TUNA_ERROR_IO;
    }
    if (!header.approved) {
        result = tuna_error_add(arena, errors, "SPEC_NOT_APPROVED", TUNA_SLICE(""),
                                TUNA_SLICE("SPEC status must be APPROVED"));
    }
    if (result == TUNA_OK && !header.matches && tuna_plan_field(plan, TUNA_FIELD_SPEC_ID).valid) {
        result = tuna_error_add(arena, errors, "SPEC_ID_MISMATCH", TUNA_SLICE(""),
                                TUNA_SLICE("SPEC ID must match spec_id"));
    }
    return result;
}
