CC ?= cc
CFLAGS ?= -O2 -Wall -Wextra
SDL_CFLAGS := $(shell sdl2-config --cflags)
SDL_LIBS := $(shell sdl2-config --libs) -lm
TARGET ?= ../../dist/input-lag-test

.PHONY: all clean

all: $(TARGET)

$(TARGET): main.c
	mkdir -p $(dir $(TARGET))
	$(CC) $(CFLAGS) $(SDL_CFLAGS) -o $@ $< $(SDL_LIBS)

clean:
	rm -f $(TARGET)
