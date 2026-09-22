#include <axsdk/axparameter.h>
#include <glib.h>
#include <stdio.h>
#include <stdlib.h>
#include <syslog.h>
#include <unistd.h>

#define APP_DIR "/usr/local/packages/hqconnect"
#define APP_BIN APP_DIR "/hqconnect.bin"

static void copy_param(AXParameter *handle, const char *name, const char *env) {
    GError *error = NULL;
    gchar *value = NULL;
    if (!ax_parameter_get(handle, name, &value, &error) || value == NULL) {
        if (error != NULL)
            g_error_free(error);
        return;
    }
    if (value[0] != '\0')
        setenv(env, value, 1);
    g_free(value);
}

int main(void) {
    GError *error = NULL;
    AXParameter *handle = ax_parameter_new("hqconnect", &error);
    if (handle == NULL) {
        syslog(LOG_ERR, "axparameter: %s", error != NULL ? error->message : "unavailable");
        if (error != NULL)
            g_error_free(error);
    } else {
        copy_param(handle, "HqEndpoint", "HQCONNECT_HQ");
        copy_param(handle, "Tenant", "HQCONNECT_TENANT");
        copy_param(handle, "Site", "HQCONNECT_SITE");
        copy_param(handle, "Camera", "HQCONNECT_CAMERA");
        copy_param(handle, "MosaicURL", "HQCONNECT_MOSAIC");
        copy_param(handle, "DetailURL", "HQCONNECT_DETAIL");
        ax_parameter_free(handle);
    }
    if (chdir(APP_DIR) != 0)
        syslog(LOG_WARNING, "chdir %s failed", APP_DIR);
    char *argv[] = {APP_BIN, "-serve", NULL};
    execv(APP_BIN, argv);
    syslog(LOG_ERR, "exec %s failed", APP_BIN);
    return 1;
}
