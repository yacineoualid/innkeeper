# Mit der Website zu uns umziehen
Subject: sites

Ihre Besucher müssen davon nichts merken. Gehen Sie in dieser Reihenfolge vor, und kündigen Sie beim alten Anbieter zuletzt.

1. **Dort alles sichern.** Sie brauchen die Dateien der Website und, falls sie eine hat, ihre Datenbank. WordPress und die meisten anderen haben eine. Im Kundenbereich des alten Anbieters gibt es beides, oft als *Backup* oder *Export*.
2. **Hier eine Website anlegen.** Öffnen Sie im Panel das Projekt, dann **Sites**. Wählen Sie die Art, die Sie haben, meist PHP. Die Domain lassen Sie vorerst weg oder tragen sie schon ein: Für Besucher ändert sich nichts, bevor die Domain hierher führt.
3. **Die Dateien herbringen.** Unter **Files and access** führt **Browse files** mit einem Klick in den Ordner der Website. Bei vielen Dateien geht es mit SFTP schneller: siehe [Viele Dateien hochladen](/store/help/upload-many-files).
4. **Die Datenbank herbringen.** Legen Sie unter **Databases** eine an, mit einem Benutzer. Öffnen Sie dort phpMyAdmin, wählen Sie die Datenbank, und laden Sie Ihre Datei unter *Importieren*.
5. **Der Website ihre neue Datenbank nennen.** Sie braucht den Namen, den Benutzer und das Passwort. Bei WordPress stehen sie in der Datei `wp-config.php`.
6. **Ansehen, bevor es andere tun.** **Open the preview** zeigt die Website unter einer Adresse, die nur hierher führt.
7. **Die Domain hierher leiten.** Siehe [Ihre Domain führt noch nicht hierher](/store/help/a-domain-that-does-not-lead-here).

Warten Sie noch einige Tage, bis Sie den alten Vertrag beenden. Bis zu zwei Tage lang landen manche Besucher noch dort, und manche E-Mails auch.

Sollen die E-Mails der Domain mitkommen, richten Sie zuerst hier die Postfächer ein.
