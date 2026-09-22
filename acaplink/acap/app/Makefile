PROG1 = hqconnect
OBJS1 = hqconnect.c
PKGS = glib-2.0 axparameter

CFLAGS += $(shell PKG_CONFIG_PATH=$(PKG_CONFIG_PATH) pkg-config --cflags $(PKGS))
LDLIBS += $(shell PKG_CONFIG_PATH=$(PKG_CONFIG_PATH) pkg-config --libs $(PKGS))
CFLAGS += -Wall -Wextra -Werror

.PHONY: all clean

all: $(PROG1)

$(PROG1): $(OBJS1)
	$(CC) $< $(CFLAGS) $(LDFLAGS) $(LDLIBS) -o $@
	$(STRIP) $@

clean:
	rm -f $(PROG1) *.o *.eap* *_LICENSE.txt package.conf* param.conf
