# kmsgrab GETFB2 shim

Workaround for older Linux kernels where ffmpeg's `kmsgrab` input fails with
`Failed to get framebuffer ...: Invalid argument`.

Recent ffmpeg/libdrm tries `drmModeGetFB2` first and only falls back to the
legacy `drmModeGetFB` path if it returns `ENOSYS`. Some older kernels (e.g.
Linux 4.4 on the R36S) return `EINVAL` for `GETFB2`, so kmsgrab aborts.
This preload library makes `drmModeGetFB2` return `NULL` with `ENOSYS`.

Build (cross-compiled for aarch64 using Zig):

```sh
make -C tools/kmsgrab-getfb2-shim
```

That produces `dist/libdrm_getfb2_shim-arm64.so`. Run the agent with it
preloaded when using `--source kmsdrm` on an affected kernel:

```sh
LD_PRELOAD=/path/to/libdrm_getfb2_shim-arm64.so \
  ./handbeam-agent --source kmsdrm --kms-device /dev/dri/card0 ...
```
