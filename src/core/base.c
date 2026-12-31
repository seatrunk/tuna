#include "tuna/base.h"

#define TUNA_SORT_RUN 8u

void tuna_sort_u32(uint32_t *values, uint32_t *scratch, size_t count, tuna_compare_u32 compare, const void *context) {
    uint32_t *source = values;
    uint32_t *target = scratch;
    size_t start;
    size_t width;
    for (start = 0; start < count; start += TUNA_SORT_RUN) {
        size_t end = count - start < TUNA_SORT_RUN ? count : start + TUNA_SORT_RUN;
        size_t i;
        for (i = start + 1; i < end; i++) {
            uint32_t value = values[i];
            size_t slot = i;
            while (slot > start && compare(context, values[slot - 1], value) > 0) {
                values[slot] = values[slot - 1];
                slot--;
            }
            values[slot] = value;
        }
        if (end == count) {
            break;
        }
    }
    for (width = TUNA_SORT_RUN; width < count; width *= 2) {
        uint32_t *swap;
        size_t output = 0;
        start = 0;
        while (start < count) {
            size_t middle = count - start < width ? count : start + width;
            size_t end = count - middle < width ? count : middle + width;
            size_t left = start;
            size_t right = middle;
            if (middle == end || compare(context, source[middle - 1], source[middle]) <= 0) {
                memcpy(target + start, source + start, (end - start) * sizeof(*source));
                output = end;
            } else {
                while (left < middle && right < end) {
                    if (compare(context, source[left], source[right]) <= 0) {
                        target[output++] = source[left++];
                    } else {
                        target[output++] = source[right++];
                    }
                }
                while (left < middle) {
                    target[output++] = source[left++];
                }
                while (right < end) {
                    target[output++] = source[right++];
                }
            }
            start = end;
        }
        swap = source;
        source = target;
        target = swap;
        if (width > count / 2) {
            break;
        }
    }
    if (source != values && count > 0) {
        memcpy(values, source, count * sizeof(*values));
    }
}

static uint64_t rotate(uint64_t value, unsigned bits) {
    return (value << bits) | (value >> (64u - bits));
}

static void sip_round(uint64_t state[4]) {
    state[0] += state[1];
    state[1] = rotate(state[1], 13);
    state[1] ^= state[0];
    state[0] = rotate(state[0], 32);
    state[2] += state[3];
    state[3] = rotate(state[3], 16);
    state[3] ^= state[2];
    state[0] += state[3];
    state[3] = rotate(state[3], 21);
    state[3] ^= state[0];
    state[2] += state[1];
    state[1] = rotate(state[1], 17);
    state[1] ^= state[2];
    state[2] = rotate(state[2], 32);
}

uint64_t tuna_hash(tuna_slice value, uint64_t seed) {
    uint64_t second = seed * UINT64_C(0x9e3779b97f4a7c15) + UINT64_C(0xbf58476d1ce4e5b9);
    uint64_t state[4];
    uint64_t word = 0;
    size_t offset = 0;
    size_t i;
    state[0] = seed ^ UINT64_C(0x736f6d6570736575);
    state[1] = second ^ UINT64_C(0x646f72616e646f6d);
    state[2] = seed ^ UINT64_C(0x6c7967656e657261);
    state[3] = second ^ UINT64_C(0x7465646279746573);
    while (value.len - offset >= 8) {
        memcpy(&word, value.ptr + offset, 8);
        state[3] ^= word;
        sip_round(state);
        state[0] ^= word;
        offset += 8;
    }
    word = (uint64_t)value.len << 56;
    for (i = 0; offset + i < value.len; i++) {
        word |= (uint64_t)(unsigned char)value.ptr[offset + i] << (8 * i);
    }
    state[3] ^= word;
    sip_round(state);
    state[0] ^= word;
    state[2] ^= 0xff;
    sip_round(state);
    sip_round(state);
    sip_round(state);
    return state[0] ^ state[1] ^ state[2] ^ state[3];
}
