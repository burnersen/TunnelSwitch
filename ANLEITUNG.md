# TunnelSwitch: Anleitung

**[← Zurück zur Übersicht](README.de.md)** · [English](MANUAL.md)

## Wofür es gut ist

- **Dich bei Webseiten mit der IP deines Servers anmelden.** Manche Seiten binden einen Login oder einen Link an die IP. Meldest du dich durch den Tunnel an, kann der Server damit weitermachen.
- **Remotedesktop ohne offenen Port** im Internet.
- **Seiten, die es nur auf dem Server gibt** oder in seinem Netz: ein Router, eine Datenbank, eine Verwaltungsseite, die nur auf `127.0.0.1` hört.
- **Fremdes WLAN:** Im Hotel spricht der Browser nur mit deinem Server, verschlüsselt.
- **Andere Programme:** alles mit einer Proxy-Einstellung, zum Beispiel `yt-dlp --proxy socks5h://127.0.0.1:1080 ...`.

Gut zu wissen: Downloads durch den Tunnel gehen erst zum Server und dann über deine eigene Leitung. Schneller als deine Leitung zu Hause werden sie also nicht. Und manche Seiten, vor allem Streamingdienste, lassen IPs aus Rechenzentren nicht rein.

## Einen Server hinzufügen

1. **Server hinzufügen**, dann sein Name oder seine IP. Läuft SSH nicht auf Port 22, häng den Port an: `server.example.com:2222`.
2. TunnelSwitch zeigt den **Fingerabdruck** des Servers. Vergleiche ihn einmal, der Befehl dafür steht auf der Seite. Antwortet später ein anderer Server, verbindet TunnelSwitch nicht und sagt es dir.
3. Such dir aus, wie du dich anmeldest:

| Weg | Was passiert | Wann |
|---|---|---|
| **Eigener Tunnel-Benutzer** (empfohlen) | Du meldest dich einmal als root oder mit sudo an. TunnelSwitch legt auf dem Server den Benutzer `tunnelswitch` an, ohne Passwort und ohne Shell, der nur tunneln darf. Ab dann wird ein Schlüssel benutzt, den nur dein Windows-Konto lesen kann. Deine Anmeldung wird nicht gespeichert. | fast immer |
| **Vorhandene Anmeldung**, auch root | Auf dem Server ändert sich nichts. Passwort (nur mit Haken gespeichert) oder Schlüsseldatei. | du darfst am Server nichts ändern, oder du willst das Terminal als dieser Benutzer |
| **Selbst einrichten** | Wie der erste Weg, aber du fügst die Befehle in ein Terminal auf dem Server ein und gibst hier kein Passwort ein. | du willst sehen, was gemacht wird |

`/var/lib/tunnelswitch` gehört root, der Schlüssel trägt `restrict,port-forwarding`. Klappt der neue Benutzer nicht, zum Beispiel weil der Server nur bestimmte Benutzer reinlässt, wird er wieder entfernt, und du erfährst, welche Zeile in der `sshd_config` im Weg ist.

**Was ein Tunnel erreicht:** alles, was der Server selbst erreicht, auch Dienste, die nur auf seinem `127.0.0.1` hören. Genau dadurch klappt der Remotedesktop durch den Tunnel, und deshalb solltest du auf die Anmeldung aufpassen.

## Benutzen

- **Der Schalter** verbindet und trennt. Dieselben Server stehen im Menü des Symbols (Rechtsklick). Der Punkt am Symbol zeigt, wie es steht: grün verbunden, orange verbindet, rot da musst du ran.
- **Browser durch den Tunnel öffnen** öffnet ein Fenster mit eigenem Profil, eins pro Server und Browser. Logins und Cookies bleiben dort, dein normaler Browser bleibt, wie er ist. Erweiterungen musst du dort einmal installieren.
- **Adresse für den Browser:** Du kannst sie in jeden Browser oder jedes Programm selbst eintragen, **Adresse eintragen** zeigt wie. Der Port bleibt gleich, einmal reicht also. Ist der Tunnel aus, antwortet die Adresse mit einer Seite, die das sagt. Es geht nichts auf direktem Weg raus.
- **Dein normaler Firefox per Klick:** Lade `TunnelSwitch-firefox.xpi` aus der [neuesten Version](https://github.com/burnersen/TunnelSwitch/releases/latest), zieh die Datei in ein Firefox-Fenster und bestätige. Erlaube dabei private Fenster, sonst lässt Firefox das Umstellen nicht zu. Ein Klick auf das Symbol schickt Firefox über den Server (grüner Punkt), der nächste stellt es zurück. In Firefox selbst bleibt „Kein Proxy“ stehen, und andere Proxy-Erweiterungen müssen aus sein. Hat dein Server eine andere Adresse als `127.0.0.1:1080`: Rechtsklick auf das Symbol > Erweiterung verwalten > Einstellungen.
- **Das Menü am Symbol** (Rechtsklick) reicht für jeden Tag, ganz ohne die Seite: Server ein- und ausschalten, die Adresse für den Browser kopieren, die Adresse der Seite mit den Schaltern kopieren.
- **Die Seite mit den Schaltern im Browser deiner Wahl:** Beim ersten Start fragt TunnelSwitch, ob es den Standardbrowser nehmen darf. Bei Nein wird die Adresse kopiert: Füge sie in deinen Browser ein und setz ein Lesezeichen, `http://127.0.0.1:8791/`. Das Lesezeichen gilt weiter, auch nach einem Neustart und einem Update. Es geht in jedem Browser auf diesem PC. Die Seite ist da, solange TunnelSwitch läuft.
- **Webseiten sehen jetzt** zeigt die IP des Servers, wie das Internet sie sieht.
- **Dienst hinzufügen:** Remotedesktop, eine Webseite oder ein anderer Port des Servers auf diesem Computer. `127.0.0.1:3389` als Ziel ist der Remotedesktop des Servers selbst, `192.168.1.20:80` wäre ein anderes Gerät in seinem Netz.
- **Terminal** öffnet ein Konsolenfenster mit SSH auf dem Server, mit der Anmeldung, die du benutzt hast. Nach dem Passwort fragt es selbst.
- **Entfernen** löscht den Server aus der Liste, samt gespeicherter Anmeldung und den Browserprofilen, und auf Wunsch auch den Tunnel-Benutzer auf dem Server.

Bricht die Verbindung ab, versucht es TunnelSwitch nach 1, 2, 5, 10 und 30 Sekunden und dann jede Minute wieder, bis du ausschaltest. Ein falsches Passwort wird nie zweimal probiert, damit dich der Server nicht aussperrt.

## Einstellungen

| Einstellung | Standard | Bedeutung |
|---|---|---|
| Sprache | wie Windows | Deutsch oder Englisch |
| Mit Windows starten | aus | startet für dein Konto, ohne Adminrechte, und öffnet die Seite nicht |
| Browser für diese Seite | fragt beim ersten Start | der Standardbrowser, einer der installierten oder keiner: Dann öffnest du die Seite per Lesezeichen, und ein Klick auf das Symbol kopiert ihre Adresse |
| Diese Seite beim Start von TunnelSwitch öffnen | an | aus: TunnelSwitch startet still, nur das Symbol erscheint |
| Melden, wenn ein Tunnel verbunden ist oder abbricht | an | die Meldungen des Symbols |
| Zeigen, welche Adresse Webseiten sehen | an | fragt durch den Tunnel checkip.amazonaws.com oder api.ipify.org |
| Einmal am Tag nach einer neuen Version sehen | an | fragt GitHub nach der Nummer der neuesten Version, sonst wird nichts gesendet |
| Neue Versionen von selbst installieren | aus | nur solange kein Tunnel an ist und die Seite zu ist, sonst kommt der Hinweis |

Pro Server unter **Bearbeiten**: Name, SSH-Port, Port der Adresse für den Browser, Dienste, und ob er beim Start von TunnelSwitch verbindet.

## Wo die Dateien liegen

| Was | Wo |
|---|---|
| Server und Einstellungen | `%APPDATA%\TunnelSwitch\TunnelSwitch.json` |
| Browserprofile der Tunnel | `%LOCALAPPDATA%\TunnelSwitch\browser` |
| Log | `%LOCALAPPDATA%\TunnelSwitch\logs\tunnelswitch.log`, höchstens 2 MB, drei ältere Teile bleiben |

**Portabel:** Mit einer leeren Datei `portable.txt` neben der EXE bleibt alles in diesem Ordner. Gespeicherte Anmeldungen lassen sich trotzdem nur mit demselben Windows-Konto öffnen.

**Update:** Gibt es eine neue Version, steht das auf der Seite: **Jetzt aktualisieren** lädt sie, vergleicht ihre Prüfsumme mit der Liste der Version, probiert, ob sie startet, legt sie an ihren Platz und startet sie. Eingeschaltete Tunnel sind ein paar Sekunden weg und kommen dann wieder. Die vorherige Version bleibt als `TunnelSwitch.exe.bak` daneben, mit **Vorherige Version zurückholen** in den Einstellungen kommst du zu ihr zurück (das Installieren von selbst geht dabei aus). Von Hand: TunnelSwitch beenden (Rechtsklick aufs Symbol), EXE ersetzen, wieder starten. Die Firefox-Erweiterung bleibt, wie sie ist.

**Deinstallieren:** die Server in der Liste entfernen (samt Tunnel-Benutzer), *Mit Windows starten* ausschalten, beenden, die EXE und die Ordner oben löschen.

## Wie es geschützt ist

- Der Schlüssel des Servers wird geprüft, bevor ein Passwort rausgeht.
- Gespeicherte Passwörter und Schlüssel versiegelt Windows (DPAPI) für dein Konto. Die Seite bekommt sie nie zurück.
- Die Adresse für den Browser und die Dienste hören nur auf `127.0.0.1`: Andere Geräte kommen nicht dran. Jedes Programm auf deinem PC schon, so ist das bei einem Proxy ohne Passwort.
- Die Seite von TunnelSwitch geht nur für dein Windows-Konto auf: TunnelSwitch fragt Windows, wessen Programm da anklopft. Andere Konten auf dem PC, andere Geräte und andere Webseiten werden abgewiesen.
- Keine Telemetrie, kein Konto. Einmal am Tag fragt es GitHub nach der Nummer der neuesten Version, das kannst du ausschalten.

## Passwörter und Schlüssel: was du aufheben musst

Nur die Anmeldung deines Servers (root oder ein Benutzer mit sudo), am besten in einem Passwortmanager. Alles andere kann TunnelSwitch neu machen:

- **Der Tunnel-Benutzer hat kein Passwort.** TunnelSwitch erzeugt einen Schlüssel, speichert ihn verschlüsselt und benutzt ihn von selbst. Du siehst ihn nie.
- **EXE gelöscht oder ersetzt:** Es geht nichts verloren, die Dateien liegen in den Ordnern oben.
- **Dateien weg, neuer PC oder Windows neu installiert:** Füge den Server wieder hinzu und melde dich einmal als root oder mit sudo an. Er bekommt einen neuen Schlüssel.
- **Alte Zugänge auf dem Server:** TunnelSwitch erkennt die, die es selbst angelegt hat. Der verlorene vom selben PC verschwindet von selbst. Gibt es noch andere, nennt es dir PC und Datum und fragt, bevor es etwas ändert: löschen, oder für einen zweiten PC behalten. Schlüssel, die du von Hand eingetragen hast, bleiben immer.
- **Mehrere PCs** können den Tunnel benutzen, jeder mit eigenem Zugang, auch gleichzeitig. **Andere PCs abmelden** beim Server lässt nur den PC übrig, an dem du gerade sitzt.
- *Entfernen* mit dem Haken für den Tunnel-Benutzer löscht den Zugang dieses PCs, und den Benutzer gleich mit, wenn kein anderer mehr da ist.

## Wenn etwas nicht klappt

| Was du siehst | Was hilft |
|---|---|
| **Benutzer oder Passwort ist falsch** bei root | Viele Server lassen root nur mit Schlüssel rein. Nimm eine Schlüsseldatei oder einen anderen Benutzer, der sudo benutzen darf. |
| Der Server **ist nicht erreichbar** | Stimmen Adresse und Port? Lässt die Firewall des Servers oder des Anbieters SSH durch? Ging es vorher, hat dich der Server vielleicht für eine Weile ausgesperrt (fail2ban). |
| **Der Server lässt nur bestimmte Benutzer rein** | Trag `tunnelswitch` in die genannte Zeile der `/etc/ssh/sshd_config` ein, starte SSH neu und versuch es noch mal. |
| **Der Server erlaubt keine Tunnel** | `AllowTcpForwarding yes` in der `/etc/ssh/sshd_config`. |
| **Ein anderer Fingerabdruck** | Normal, wenn der Server neu aufgesetzt wurde. Sonst nicht weitermachen. |
| **Das ist ein Schlüssel von PuTTY** | In PuTTYgen öffnen, *Conversions > Export OpenSSH key*. |
| Eine Seite sagt trotzdem nein | Sie lehnt IPs aus Rechenzentren ab. Daran kann TunnelSwitch nichts ändern. |

Mehr steht im Log, **Log öffnen** ist im Menü des Symbols.
