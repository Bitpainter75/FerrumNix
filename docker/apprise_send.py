#!/usr/bin/env python3
"""
apprise_send: einen Hinweis über Apprise an genau ein Ziel schicken.

FerrumNix ruft das Programm je Ziel auf. Auftrag als JSON auf stdin, nie als Argument, denn die
Adresse enthält Kennwörter und wäre sonst in der Prozessliste zu sehen:

    {"mode": "check" | "send", "url": "...", "title": "...", "body": "...", "type": "info",
     "network": "public" | "private" | "any"}

Antwort als JSON auf stdout: {"ok": true, "service": "ntfy"} oder {"ok": false, "code": "...",
"error": "..."}.

Sicherheit: Adressen trägt jedes Konto ein, auch eines ohne Administratorrechte. Manche Dienste
lesen Dateien (Vorlagen, Schlüssel), andere sprechen beliebige Rechner an. Ein Haken im
Python-Interpreter lässt deshalb nur Dateien der Python-Installation und wenige des Systems öffnen,
startet keine Programme und prüft jede Verbindung nach der Namensauflösung:
    public   nur öffentliche Adressen (Vorgabe)
    private  auch das Heimnetz, nie der Rechner selbst
    any      auch der Rechner selbst (Administratoren)
Link-local (Metadaten-Dienste), Multicast und Unix-Sockets sind immer gesperrt.
"""

import ipaddress
import json
import logging
import os
import sys

MAX_ERROR = 300

# Arten, die nur auf dem Rechner selbst etwas anzeigen: im Container sinnlos.
LOCAL_SCHEMES = {"dbus", "kde", "qt", "glib", "gio", "gnome", "macosx", "windows", "syslog", "blink1"}

# Dateien außerhalb der Python-Installation, die Apprise und seine Pakete brauchen.
SYSTEM_FILES = ("/etc/mime.types", "/etc/localtime", "/etc/os-release", "/usr/lib/os-release", "/dev/null", "/dev/urandom")
SYSTEM_DIRS = ("/etc/ssl", "/usr/share/zoneinfo", "/usr/share/ca-certificates")

NAT64 = ipaddress.ip_network("64:ff9b::/96")
LOCAL_NAT64 = ipaddress.ip_network("64:ff9b:1::/48")
COMPATIBLE = ipaddress.ip_network("::/96")


def embedded(ip):
    """Die IPv4-Adresse in einer IPv6-Adresse (gemappt, 6to4, NAT64, kompatibel), sonst ip."""
    if ip.version == 4:
        return ip
    if ip.ipv4_mapped:
        return ip.ipv4_mapped
    if ip.sixtofour:
        return ip.sixtofour
    if ip in NAT64 or (ip in COMPATIBLE and int(ip) > 1):
        return ipaddress.ip_address(int(ip) & 0xFFFFFFFF)
    return ip


def allowed(addr: str, network: str) -> bool:
    ip = ipaddress.ip_address(addr.split("%")[0])
    if ip.version == 6 and (ip in LOCAL_NAT64 or ip.teredo):
        return False
    ip = embedded(ip)
    if ip.is_link_local or ip.is_multicast or ip.is_unspecified or str(ip) == "255.255.255.255":
        return False
    if ip.is_loopback:
        return network == "any"
    if ip.is_global:
        return True
    return network in ("private", "any")


class Refused(PermissionError):
    pass


refused: list[str] = []


def guard(network: str) -> None:
    lib = os.path.dirname(os.path.realpath(os.__file__))
    dirs = tuple(os.path.realpath(d) + os.sep for d in (sys.prefix, lib, *SYSTEM_DIRS))
    files = {f for f in SYSTEM_FILES} | {os.path.realpath(f) for f in SYSTEM_FILES}

    def check_address(addr) -> None:
        if not isinstance(addr, tuple) or not addr:
            raise Refused("not allowed")
        try:
            ok = allowed(str(addr[0]), network)
        except ValueError:
            ok = False  # ein Name statt einer Adresse: nicht geprüft, also nicht erlaubt
        if not ok:
            # 0.0.0.0 ist die Antwort eines DNS-Filters im Netz, kein Rechner.
            refused.append("alert_dns_blocked" if str(addr[0]) in ("0.0.0.0", "::") else "alert_private")
            raise Refused("target address not allowed")

    def hook(event: str, args: tuple) -> None:
        if event == "open":
            if isinstance(args[0], int):
                return
            path = os.path.realpath(os.fsdecode(args[0]))
            if path not in files and not path.startswith(dirs):
                raise Refused("access denied")
        elif event in ("subprocess.Popen", "os.system", "os.exec", "os.posix_spawn", "os.fork", "os.forkpty", "pty.spawn", "ctypes.dlopen"):
            raise Refused("not allowed")
        elif event in ("socket.connect", "socket.sendto", "socket.sendmsg"):
            if event == "socket.connect" or args[1] is not None:
                check_address(args[1])

    sys.addaudithook(hook)


class Collect(logging.Handler):
    """Sammelt die Meldungen von Apprise; die erste nennt meist den Grund."""

    def __init__(self) -> None:
        super().__init__(logging.WARNING)
        self.lines: list[str] = []

    def emit(self, record: logging.LogRecord) -> None:
        self.lines.append(" ".join(record.getMessage().split()))


def run(job: dict) -> dict:
    import apprise

    log = logging.getLogger("apprise")
    log.handlers = []
    log.propagate = False
    log.setLevel(logging.WARNING)
    seen = Collect()
    log.addHandler(seen)

    url = str(job.get("url", "")).strip()
    if "://" not in url or url.split("://", 1)[0].lower() in LOCAL_SCHEMES:
        return {"ok": False, "code": "alert_bad_url"}
    asset = apprise.AppriseAsset(app_id="FerrumNix", app_desc="FerrumNix", app_url="https://github.com/Bitpainter75/FerrumNix", storage_mode="memory")
    target = apprise.Apprise.instantiate(url, asset=asset, suppress_exceptions=True)
    if target is None:
        return {"ok": False, "code": "alert_bad_url"}
    service = str(target.service_name or url.split("://", 1)[0])
    if job.get("mode") != "send":
        return {"ok": True, "service": service}
    sender = apprise.Apprise(asset=asset)
    sender.add(target)
    if sender.notify(title=job.get("title", ""), body=job.get("body", ""), notify_type=job.get("type") or "info", body_format="text"):
        return {"ok": True, "service": service}
    if refused:
        return {"ok": False, "code": refused[0], "service": service}
    # Die Adresse selbst steht nie in der Antwort.
    error = " ".join(seen.lines[:2]).replace(url, "...")[:MAX_ERROR]
    return {"ok": False, "code": "alert_send_failed", "service": service, "error": error}


def main() -> int:
    job = json.load(sys.stdin)
    network = job.get("network")
    guard(network if network in ("private", "any") else "public")
    try:
        res = run(job)
    except Exception as err:  # noqa: BLE001 - jede Ursache wird gemeldet, ohne Text aus der Adresse
        res = {"ok": False, "code": refused[0] if refused else "alert_send_failed", "error": type(err).__name__}
    json.dump(res, sys.stdout)
    return 0


if __name__ == "__main__":
    sys.exit(main())
