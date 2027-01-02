# Mit der Website zu uns umziehen
Subject: sites

Ihre Besucher müssen davon nichts merken. Kündigen Sie beim alten Anbieter zuletzt.

## Von einem Anbieter mit cPanel

Alles kommt von selbst mit: Dateien, Datenbanken, Postfächer mit ihren E-Mails, Adressen und geplante Aufgaben.

1. **Lassen Sie cPanel eine vollständige Sicherung machen.** Auf Englisch heißt der Weg dorthin *Files*, *Backup Wizard*, *Back Up*, *Full Backup*. Laden Sie die Datei herunter. Ihr Name beginnt mit *backup-*.
2. Öffnen Sie hier im Panel Ihr leeres Projekt, und wählen Sie **I have a site elsewhere**. Laden Sie die Datei hoch. Bricht die Verbindung ab, wählen Sie dieselbe Datei noch einmal, und es geht weiter.
3. **Lesen Sie, was mitkommt.** Wählen Sie dann **Bring it here**.
4. **Sehen Sie sich Ihre Website an.** Den Link dorthin haben nur Sie. Wählen Sie dann **Go live**.
5. **Ändern Sie Ihre Domain.** Auf der Seite steht, was zu ändern ist und wo.

Schließen Sie einen Shop dort, bevor Sie die Sicherung machen, damit keine Bestellung verloren geht. Steht auf der Seite, dass wir Websites herbringen, dann schreiben Sie uns: Wir machen das für Sie.

## Von jedem anderen Anbieter

1. **Dort alles sichern.** Sie brauchen die Dateien der Website und, falls sie eine hat, ihre Datenbank. WordPress und die meisten anderen haben eine. Im Kundenbereich des alten Anbieters gibt es beides, oft als *Backup* oder *Export*.
2. **Hier eine Website anlegen.** Öffnen Sie im Panel das Projekt, dann **Sites**. Wählen Sie die Art, die Sie haben, meist PHP. Die Domain lassen Sie vorerst weg oder tragen sie schon ein: Für Besucher ändert sich nichts, bevor die Domain hierher führt.
3. **Die Dateien herbringen.** **Files** beginnt im Ordner Ihrer Website oder hat ihn links stehen. Ziehen Sie die Dateien dorthin. Bei mehr als tausend Dateien nehmen Sie SFTP: siehe [Viele Dateien hochladen](/store/help/upload-many-files).
4. **Die Datenbank herbringen.** Legen Sie unter **Databases** eine an, mit einem Benutzer. **Look inside** öffnet phpMyAdmin: wählen Sie dort die Datenbank, und laden Sie Ihre Datei unter *Importieren*.
5. **Der Website ihre neue Datenbank nennen.** Sie braucht den Namen, den Benutzer und das Passwort. Bei WordPress stehen sie in der Datei `wp-config.php`.
6. **Ansehen, bevor es andere tun.** Auf der Seite der Website steht unter **Address** ihre **Preview**: eine Adresse, die nur hierher führt.
7. **Die Domain hierher leiten.** Siehe [Ihre Domain führt noch nicht hierher](/store/help/a-domain-that-does-not-lead-here).

Sollen die E-Mails der Domain mitkommen, richten Sie zuerst hier die Postfächer ein. Jedes kann seine alten E-Mails holen.

Warten Sie noch einige Tage, bis Sie den alten Vertrag beenden. Bis zu zwei Tage lang landen manche Besucher noch dort, und manche E-Mails auch.
