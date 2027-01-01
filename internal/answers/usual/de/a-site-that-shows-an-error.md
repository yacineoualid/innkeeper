# Ihre Website zeigt einen Fehler
Subject: sites

## Nachsehen, was die Website sagt

Öffnen Sie im Panel die Website. Ganz oben steht, seit wann sie nicht geht und was kurz davor geändert wurde. Darunter steht bei **What it says** ihr letzter Fehler, meist mit der Datei, aus der er kommt. **Read the log** zeigt mehr.

Ging sie gestern noch, stellt **Go back to an earlier day** den Stand der letzten Nacht wieder her. Was seither auf ihr geschrieben wurde, ist dann weg, zum Beispiel Bestellungen und Kommentare. Der jetzige Stand wird sieben Tage aufgehoben.

## Es begann nach einem Update von WordPress

Auf der Seite der Website hat der Teil über WordPress **Undo the last change**. Das bringt die Dateien und die Datenbank von vor dem letzten Update zurück, das Sie im Panel gemacht haben. Was seither auf der Website geschrieben wurde, ist dann weg, zum Beispiel Bestellungen und Kommentare. Tun Sie es also bald oder gar nicht.

Liegt es an einem Plugin, können Sie auch unter **Files** im Ordner `wp-content/plugins` den des Plugins öffnen und ihm mit **Rename, or move** einen anderen Namen geben. WordPress läuft dann ohne es weiter.

## Es begann nach einer neuen Version von PHP

Öffnen Sie auf der Seite der Website **What it runs**, wählen Sie die frühere **PHP version**, und speichern Sie. Suchen Sie dann nach einer neueren Version des Themes oder Plugins, das im Fehlerprotokoll steht.

## Es heißt, der Speicher reiche nicht oder die Zeit sei um

Öffnen Sie auf der Seite der Website **What it runs**, und erhöhen Sie **Memory limit (MiB)** oder **Execution time (seconds)** ein wenig. Hilft das nicht lange, will ein Plugin zu viel.

## Es heißt, die Datenbank sei nicht erreichbar

Schauen Sie unter **Databases**, ob es die Datenbank und ihren Benutzer noch gibt. Ein neues Passwort dort muss auch in der Datei mit den Einstellungen der Website stehen, zum Beispiel in `wp-config.php`.

## Nichts hilft

Fragen Sie uns, und schreiben Sie, seit wann es so ist und was Sie davor geändert haben.
