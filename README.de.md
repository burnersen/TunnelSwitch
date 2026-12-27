<div align="center">

# TunnelSwitch

[English](README.md) · **Deutsch**

### Mit der Adresse deines eigenen Servers ins Internet, per Schalter

Ein kleines Windows-Programm, das einen SSH-Tunnel zu einem Server deiner Wahl öffnet und dir eine Adresse für den Browser gibt. Eine EXE, nichts zu installieren.

**[⬇️ Herunterladen](https://github.com/burnersen/TunnelSwitch/releases/latest)** · **[📖 Anleitung](ANLEITUNG.md)** · **[☕ Kaffee ausgeben](https://ko-fi.com/burnersen)**

<img src="docs/screenshot-de.png" alt="TunnelSwitch mit einem verbundenen Server: die Adresse für den Browser, die Adresse, die Webseiten sehen, und sein Remotedesktop" width="760">

</div>

## ⚡ In 30 Sekunden

1. `TunnelSwitch.exe` herunterladen und starten. Es fragt, in welchem Browser seine Seite aufgehen soll, das Symbol sitzt unten rechts in der Taskleiste.
2. **Server hinzufügen**: Adresse eingeben, Fingerabdruck vergleichen, einmal anmelden.
3. **Browser durch den Tunnel öffnen**. Webseiten sehen jetzt die Adresse deines Servers.

## ✨ Was es kann

- **Jeder Server, den du per SSH erreichst**, auch mehrere gleichzeitig, jeder mit eigenem Schalter.
- **Jeder Browser:** ein Fenster mit eigenen Logins per Klick (Chrome, Edge, Firefox, Brave, Vivaldi und andere), oder du trägst die Adresse `127.0.0.1:1080` in den Browser oder das Programm deiner Wahl ein. SOCKS5 und HTTP, ohne Passwort.
- **Dein normaler Firefox:** eine [kleine Erweiterung](extension/src) stellt ihn mit einem Klick auf den Server um und wieder zurück. Sie darf nur die Proxy-Einstellung ändern, sonst nichts: kein Zugriff auf Seiten, keine Daten.
- **Alles andere bleibt, wie es ist:** Nur was die Adresse benutzt, geht durch den Tunnel.
- **Nichts geht daran vorbei:** Ist der Tunnel aus, lehnt die Adresse ab, statt direkt rauszugehen.
- **Remotedesktop ohne offenen Port:** der Remotedesktop, eine Webseite oder ein anderer Dienst des Servers, nur auf deinem PC.
- **Ein Benutzer auf dem Server, der nur tunneln darf**, beim ersten Anmelden für dich angelegt. Oder eine vorhandene Anmeldung, auch root. Oder du fügst die Befehle selbst ein.
- **Verbindet von selbst neu** nach Standby, WLAN-Wechsel oder Neustart des Servers.
- **Updates per Klick,** vor dem Tausch geprüft, die vorherige Version bleibt als Sicherung da.
- **Deutsch und Englisch.**

## 💻 Voraussetzungen

- Windows 10 oder 11 (x64 oder ARM64), keine Adminrechte.
- Ein Server mit SSH, zum Beispiel ein kleiner Linux-Server. TunnelSwitch bringt keinen Server mit und ist kein VPN-Dienst.

**Windows SmartScreen** warnt vielleicht, weil die Dateien noch nicht digital signiert sind. Wähle „Weitere Informationen“ und dann „Trotzdem ausführen“. Jede Version wird von GitHub Actions aus diesem Repository gebaut, die Prüfsummen stehen in `SHA256SUMS.txt`.

Alles Weitere steht in der [Anleitung](ANLEITUNG.md). Lizenz: GPL-3.0-only ([LICENSE](LICENSE)), ohne Gewähr. Fehler oder Idee? [Schreib ein Issue](https://github.com/burnersen/TunnelSwitch/issues).
