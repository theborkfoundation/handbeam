#include <errno.h>

/*
 * Old kernels (such as the 4.4 kernel on the R36S) do not support the
 * DRM_IOCTL_MODE_GETFB2 ioctl and return EINVAL. ffmpeg's kmsgrab input only
 * falls back to the legacy GETFB path on ENOSYS, so make it report ENOSYS.
 */
void *drmModeGetFB2(int fd, unsigned int buffer_id)
{
    (void)fd;
    (void)buffer_id;
    errno = ENOSYS;
    return 0;
}
