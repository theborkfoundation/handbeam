ZIG ?= zig
CROSS_CC ?= $(ZIG) cc -target aarch64-linux-gnu
CFLAGS ?= -shared -fPIC -O2
TARGET ?= ../../dist/libdrm_getfb2_shim-arm64.so

.PHONY: all clean

all: $(TARGET)

$(TARGET): getfb2_shim.c
	mkdir -p $(dir $(TARGET))
	$(CROSS_CC) $(CFLAGS) -o $@ $<

clean:
	rm -f $(TARGET)
