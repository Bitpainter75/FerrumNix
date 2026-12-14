// Sperre für x2t beim Zeichnen von Vorschaubildern (geladen mit ld.so --preload, siehe
// prepare.sh und internal/eurooffice/render.go). Dokumente können Bilder und andere Inhalte aus dem
// Netz oder von der Platte des Servers verlinken, und x2t holt sie. Deshalb:
//   - Sockets gibt es nur als AF_UNIX, die Namensauflösung findet nichts,
//   - x2t darf keine anderen Programme starten (exec, posix_spawn, system),
//   - geöffnet wird nur, was in den Ordnern aus FNX_READ (lesen) und FNX_WRITE (lesen und schreiben)
//     liegt, je Zeile einer, nach dem Auflösen von Symlinks und "..", dazu die übergebene Datei
//     (/proc/self/fd/3). Ohne die Angaben geht nur die übergebene Datei.
// FNX_GUARD_LOG=1 nennt jede abgewiesene Datei auf stderr (nur zur Fehlersuche).
// Eigener Code von FerrumNix, AGPL-3.0-or-later.
#define _GNU_SOURCE
#undef _FORTIFY_SOURCE
#include <dirent.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <netdb.h>
#include <spawn.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

// --- Netz ---

int socket(int domain, int type, int protocol) {
	static int (*real)(int, int, int);
	if (domain != AF_UNIX) {
		errno = EACCES;
		return -1;
	}
	if (!real) real = dlsym(RTLD_NEXT, "socket");
	return real(domain, type, protocol);
}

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

// --- Programme ---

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
FILE *popen(const char *c, const char *m) { errno = EACCES; return NULL; }

// --- Dateien ---

#define MAX_ROOTS 16
static char *read_roots[MAX_ROOTS + 1], *write_roots[MAX_ROOTS + 1];
static int log_denied;

static void load_roots(const char *name, char **roots) {
	const char *v = getenv(name);
	char *copy = v ? strdup(v) : NULL, *save = NULL;
	int n = 0;
	for (char *l = copy ? strtok_r(copy, "\n", &save) : NULL; l && n < MAX_ROOTS; l = strtok_r(NULL, "\n", &save)) {
		char *r = realpath(l, NULL);
		if (r && strcmp(r, "/") != 0) roots[n++] = r;
	}
	free(copy);
}

__attribute__((constructor)) static void guard_init(void) {
	load_roots("FNX_READ", read_roots);
	load_roots("FNX_WRITE", write_roots);
	log_denied = getenv("FNX_GUARD_LOG") != NULL;
}

static int inside(char *const *roots, const char *p) {
	for (int i = 0; roots[i]; i++) {
		size_t n = strlen(roots[i]);
		if (strncmp(p, roots[i], n) == 0 && (p[n] == 0 || p[n] == '/')) return 1;
	}
	return 0;
}

// allowed löst path (bezogen auf den Ordner dirfd) auf und prüft ihn. Eine Datei, die es noch nicht
// gibt, zählt nach ihrem Ordner.
static int allowed(int dirfd, const char *path, int writing) {
	char full[PATH_MAX], real[PATH_MAX], link[64];
	if (!path || !*path) {
		errno = ENOENT;
		return 0;
	}
	if (!writing && (strcmp(path, "/proc/self/fd/3") == 0 || strcmp(path, "/dev/urandom") == 0)) return 1;
	if (path[0] != '/' && dirfd != AT_FDCWD) {
		snprintf(link, sizeof link, "/proc/self/fd/%d", dirfd);
		ssize_t n = readlink(link, full, sizeof full - 1);
		if (n <= 0 || (size_t)n + strlen(path) + 2 > sizeof full) goto deny;
		full[n] = '/';
		strcpy(full + n + 1, path);
	} else {
		if (strlen(path) >= sizeof full) goto deny;
		strcpy(full, path);
	}
	if (!realpath(full, real)) {
		if (errno != ENOENT) goto deny;
		char *slash = strrchr(full, '/');
		const char *base = slash ? slash + 1 : full;
		char name[NAME_MAX + 1], dir[PATH_MAX];
		if (!*base || strcmp(base, ".") == 0 || strcmp(base, "..") == 0 || strlen(base) > NAME_MAX) goto deny;
		strcpy(name, base);
		// Ein Symlink ins Leere führt beim Anlegen anderswohin.
		if (readlink(full, dir, sizeof dir) >= 0) goto deny;
		if (slash) slash[slash == full ? 1 : 0] = 0;
		else strcpy(full, ".");
		if (!realpath(full, dir)) {
			errno = ENOENT; // auch der Ordner fehlt
			return 0;
		}
		if (strlen(dir) + strlen(name) + 2 > sizeof real) goto deny;
		stpcpy(stpcpy(stpcpy(real, dir), "/"), name);
	}
	if (inside(write_roots, real) || (!writing && inside(read_roots, real))) return 1;
deny:
	if (log_denied) dprintf(2, "x2tguard: denied %s%s\n", writing ? "(write) " : "", path);
	errno = EACCES;
	return 0;
}

static int writes(int flags) {
	return (flags & O_ACCMODE) != O_RDONLY || (flags & (O_CREAT | O_TRUNC)) || (flags & O_TMPFILE) == O_TMPFILE;
}

static int open_checked(int dirfd, const char *path, int flags, mode_t mode) {
	static int (*real)(int, const char *, int, ...);
	if (!allowed(dirfd, path, writes(flags))) return -1;
	if (!real) real = dlsym(RTLD_NEXT, "openat64");
	return real(dirfd, path, flags, mode);
}

#define MODE_ARG(flags) \
	mode_t mode = 0; \
	if ((flags) & O_CREAT || ((flags) & O_TMPFILE) == O_TMPFILE) { \
		va_list ap; \
		va_start(ap, flags); \
		mode = va_arg(ap, mode_t); \
		va_end(ap); \
	}

int open(const char *p, int flags, ...) { MODE_ARG(flags) return open_checked(AT_FDCWD, p, flags, mode); }
int open64(const char *p, int flags, ...) { MODE_ARG(flags) return open_checked(AT_FDCWD, p, flags, mode); }
int openat(int d, const char *p, int flags, ...) { MODE_ARG(flags) return open_checked(d, p, flags, mode); }
int openat64(int d, const char *p, int flags, ...) { MODE_ARG(flags) return open_checked(d, p, flags, mode); }
int __open_2(const char *p, int flags) { return open_checked(AT_FDCWD, p, flags, 0); }
int __open64_2(const char *p, int flags) { return open_checked(AT_FDCWD, p, flags, 0); }
int __openat_2(int d, const char *p, int flags) { return open_checked(d, p, flags, 0); }
int __openat64_2(int d, const char *p, int flags) { return open_checked(d, p, flags, 0); }
int creat(const char *p, mode_t m) { return open_checked(AT_FDCWD, p, O_WRONLY | O_CREAT | O_TRUNC, m); }
int creat64(const char *p, mode_t m) { return open_checked(AT_FDCWD, p, O_WRONLY | O_CREAT | O_TRUNC, m); }

static FILE *fopen_checked(const char *p, const char *m) {
	static FILE *(*real)(const char *, const char *);
	if (!allowed(AT_FDCWD, p, !m || m[0] != 'r' || strchr(m, '+') != NULL)) return NULL;
	if (!real) real = dlsym(RTLD_NEXT, "fopen64");
	return real(p, m);
}

FILE *fopen(const char *p, const char *m) { return fopen_checked(p, m); }
FILE *fopen64(const char *p, const char *m) { return fopen_checked(p, m); }
FILE *freopen(const char *p, const char *m, FILE *f) { errno = EACCES; return NULL; }
FILE *freopen64(const char *p, const char *m, FILE *f) { errno = EACCES; return NULL; }

DIR *opendir(const char *p) {
	static DIR *(*real)(const char *);
	if (!allowed(AT_FDCWD, p, 0)) return NULL;
	if (!real) real = dlsym(RTLD_NEXT, "opendir");
	return real(p);
}

// Verweise könnten eine fremde Datei in den Arbeitsordner holen; x2t braucht keine.
int link(const char *a, const char *b) { errno = EACCES; return -1; }
int linkat(int d, const char *a, int e, const char *b, int f) { errno = EACCES; return -1; }
int symlink(const char *a, const char *b) { errno = EACCES; return -1; }
int symlinkat(const char *a, int d, const char *b) { errno = EACCES; return -1; }

int rename(const char *a, const char *b) {
	static int (*real)(const char *, const char *);
	if (!allowed(AT_FDCWD, a, 1) || !allowed(AT_FDCWD, b, 1)) return -1;
	if (!real) real = dlsym(RTLD_NEXT, "rename");
	return real(a, b);
}
