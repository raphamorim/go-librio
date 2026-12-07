/* The native C ABI of vt/src/native.rs. */
#include <stddef.h>
#include <stdint.h>

typedef struct rio_handle rio_handle;

typedef struct {
  uint64_t value;
  const uint8_t *data;
  size_t len;
  uint32_t panicked;
} rio_reply;

rio_handle *rio_handle_new(void);
void rio_handle_free(rio_handle *handle);
void rio_call(rio_handle *handle, uint32_t op, const uint64_t *args,
              const uint8_t *input, size_t input_len, rio_reply *reply);
