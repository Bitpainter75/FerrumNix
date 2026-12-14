#!/usr/bin/env python3
"""
apprise_send: einen Hinweis über Apprise an genau ein Ziel schicken.

FerrumNix ruft das Programm je Ziel auf. Auftrag als JSON auf stdin, nie als Argument, denn die
Adresse enthält Kennwörter und wäre sonst in der Prozessliste zu sehen:

    {"mode": "check" | "send", "url": "...", "title": "...", "body": "...", "type": "info"}

Antwort als JSON auf stdout: {"ok": true, "service": "ntfy"} oder {"ok": false, "code": "...",
"error": "..."}. Aufruf mit --deny <ordner> für das Datenverzeichnis von FerrumNix.

Sicherheit: manche Adressen nennen Dateien (Vorlagen, Schlüssel). Ein Haken im Python-Interpreter
sperrt deshalb das Öffnen von Dateien im Datenverzeichnis und den Start weiterer Programme, dazu
Verbindungen zu link-local-Adressen (Metadaten-Dienste).
"""

import ipaddress
import json
import logging
import os
import sys

MAX_ERROR = 300

# Arten, die nur auf dem Rechner selbst etwas anzeigen: im Container sinnlos.
LOCAL_SCHEMES = {"dbus", "kde", "qt", "glib", "gio", "gnome", "macosx", "windows", "syslog", "blink1"}


def guard(denied: str) -> None:
    denied = os.path.realpath(denied) if denied else ""

    def hook(event: str, args: tuple) -> None:
        if event == "open" and denied and isinstance(args[0], (str, bytes, os.PathLike)):
            path = os.path.realpath(os.fsdecode(args[0]))
            if path == denied or path.startswith(denied + os.sep):
                raise PermissionError("access denied")
        elif event in ("subprocess.Popen", "os.system", "os.exec", "os.posix_spawn", "os.fork", "os.forkpty", "pty.spawn"):
            raise PermissionError("not allowed")
        elif event == "socket.connect":
            addr = args[1]
            if isinstance(addr, tuple) and addr:
                try:
                    ip = ipaddress.ip_address(str(addr[0]).split("%")[0])
                except ValueError:
                    return
                ip = getattr(ip, "ipv4_mapped", None) or ip
                if ip.is_link_local or ip.is_multicast:
                    raise PermissionError("target address not allowed")

    sys.addaudithook(hook)


class Collect(logging.Handler):
    """Sammelt die Meldungen von Apprise; die letzte nennt meist den Grund."""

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
    # Die erste Meldung nennt den Grund, die Adresse selbst steht nie in der Antwort.
    error = " ".join(seen.lines[:2]).replace(url, "...")[:MAX_ERROR]
    return {"ok": False, "code": "alert_send_failed", "service": service, "error": error}


def main() -> int:
    denied = sys.argv[2] if len(sys.argv) > 2 and sys.argv[1] == "--deny" else ""
    job = json.load(sys.stdin)
    guard(denied)
    try:
        res = run(job)
    except Exception as err:  # noqa: BLE001 - jede Ursache wird gemeldet, ohne Text aus der Adresse
        res = {"ok": False, "code": "alert_send_failed", "error": type(err).__name__}
    json.dump(res, sys.stdout)
    return 0


if __name__ == "__main__":
    sys.exit(main())
