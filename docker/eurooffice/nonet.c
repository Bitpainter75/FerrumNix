// Sperre für x2t beim Zeichnen von Vorschaubildern (geladen mit ld.so --preload, siehe
// prepare.sh und internal/eurooffice/render.go). Dokumente können Bilder aus dem Netz verlinken;
// x2t lädt sie über curl bzw. wget nach, auch von Adressen im Heimnetz. Deshalb:
//   - connect() und sendto() mit Zieladresse außerhalb von AF_UNIX scheitern mit EACCES,
//   - die Namensauflösung findet nichts,
//   - x2t darf keine anderen Programme starten (exec, posix_spawn, system).
// Eigener Code von FerrumNix, AGPL-3.0-or-later.
#define _GNU_SOURCE
#include <errno.h>
#include <dlfcn.h>
#include <netdb.h>
#include <sys/socket.h>

int connect(int fd, const struct sockaddr *addr, socklen_t len) {
	static int (*real)(int, const struct sockaddr *, socklen_t);
	if (addr && addr->sa_family == AF_UNIX) {
		if (!real) real = dlsym(RTLD_NEXT, "connect");
		return real(fd, addr, len);
	}
	errno = EACCES;
	return -1;
}

ssize_t sendto(int fd, const void *buf, size_t n, int flags, const struct sockaddr *addr, socklen_t len) {
	static ssize_t (*real)(int, const void *, size_t, int, const struct sockaddr *, socklen_t);
	if (addr && addr->sa_family != AF_UNIX) {
		errno = EACCES;
		return -1;
	}
	if (!real) real = dlsym(RTLD_NEXT, "sendto");
	return real(fd, buf, n, flags, addr, len);
}

int getaddrinfo(const char *node, const char *service, const struct addrinfo *hints, struct addrinfo **res) {
	return EAI_FAIL;
}

// Keine anderen Programme starten (x2t lädt externe Inhalte über curl bzw. wget).
#include <spawn.h>
int execve(const char *p, char *const a[], char *const e[]) { errno = EACCES; return -1; }
int execv(const char *p, char *const a[]) { errno = EACCES; return -1; }
int execvp(const char *p, char *const a[]) { errno = EACCES; return -1; }
int execvpe(const char *p, char *const a[], char *const e[]) { errno = EACCES; return -1; }
int execl(const char *p, const char *a, ...) { errno = EACCES; return -1; }
int execlp(const char *p, const char *a, ...) { errno = EACCES; return -1; }
int execle(const char *p, const char *a, ...) { errno = EACCES; return -1; }
int fexecve(int fd, char *const a[], char *const e[]) { errno = EACCES; return -1; }
int posix_spawn(pid_t *pid, const char *p, const posix_spawn_file_actions_t *fa, const posix_spawnattr_t *at, char *const a[], char *const e[]) { return EACCES; }
int posix_spawnp(pid_t *pid, const char *p, const posix_spawn_file_actions_t *fa, const posix_spawnattr_t *at, char *const a[], char *const e[]) { return EACCES; }
int system(const char *c) { return -1; }
