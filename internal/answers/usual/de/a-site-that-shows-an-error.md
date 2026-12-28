# Ihre Website zeigt einen Fehler
Subject: sites

## Nachsehen, was die Website sagt

Öffnen Sie im Panel das Projekt, dann **Sites**, und bei der Website **Logs**. Wählen Sie **Error log** und **Errors**. Die letzten Zeilen nennen meist die Datei, die scheitert, und den Grund.

## Es begann nach einem Update von WordPress

Im Projekt unter **Sites** hat der Teil der Website über WordPress **Undo the last change**. Das bringt die Dateien und die Datenbank von vor dem letzten Update zurück, das Sie im Panel gemacht haben. Was seither auf der Website geschrieben wurde, ist dann weg, zum Beispiel Bestellungen und Kommentare. Tun Sie es also bald oder gar nicht.

Liegt es an einem Plugin, können Sie auch mit **Browse files** in den Ordner `wp-content/plugins` gehen und dem Ordner des Plugins einen anderen Namen geben. WordPress läuft dann ohne es weiter.

## Es begann nach einer neuen Version von PHP

Wählen Sie bei der Website die frühere **PHP version**, und speichern Sie. Suchen Sie dann nach einer neueren Version des Themes oder Plugins, das im Fehlerprotokoll steht.

## Es heißt, der Speicher reiche nicht oder die Zeit sei um

Erhöhen Sie bei der Website **Memory limit (MiB)** oder **Execution time (seconds)** ein wenig. Hilft das nicht lange, will ein Plugin zu viel.

## Es heißt, die Datenbank sei nicht erreichbar

Schauen Sie unter **Databases**, ob es die Datenbank und ihren Benutzer noch gibt. Ein neues Passwort dort muss auch in der Datei mit den Einstellungen der Website stehen, zum Beispiel in `wp-config.php`.

## Nichts hilft

Holen Sie die Website von gestern zurück: siehe [Etwas aus einem Backup zurückholen](/store/help/get-something-back). Oder fragen Sie uns, und schreiben Sie, seit wann es so ist und was Sie davor geändert haben.
