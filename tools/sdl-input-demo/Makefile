CC ?= cc
CFLAGS ?= -O2 -Wall -Wextra
SDL_CFLAGS := $(shell sdl2-config --cflags) $(shell pkg-config --cflags SDL2_ttf)
SDL_LIBS := $(shell sdl2-config --libs) $(shell pkg-config --libs SDL2_ttf) -lm
TARGET := ../../dist/sdl-input-demo

.PHONY: all clean

all: $(TARGET)

$(TARGET): main.c
	mkdir -p $(dir $(TARGET))
	$(CC) $(CFLAGS) $(SDL_CFLAGS) -o $@ $< $(SDL_LIBS)

clean:
	rm -f $(TARGET)
