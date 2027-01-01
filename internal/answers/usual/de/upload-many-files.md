# Viele Dateien hochladen
Subject: data

Für bis zu tausend Dateien genügt das Panel: Öffnen Sie das Projekt, dann **Files**. Ziehen Sie die Dateien auf die Liste, oder ganze Ordner.

Für mehr nehmen Sie ein Programm für SFTP, zum Beispiel FileZilla oder WinSCP. Ein Passwort gibt es nicht. An seiner Stelle haben Sie einen Schlüssel, das ist eine Datei auf Ihrem Computer.

1. **Einen Schlüssel erzeugen.** Haben Sie schon einen, gehen Sie zum nächsten Schritt. Öffnen Sie unter Windows, Mac oder Linux ein Terminal, und geben Sie `ssh-keygen -t ed25519` ein. Bestätigen Sie die Fragen. Es entstehen zwei Dateien. Die mit der Endung `.pub` ist die öffentliche.
2. **Ihn hier hinzufügen.** Öffnen Sie in **Files** **Other ways in**, und wählen Sie **Add a key**. Fügen Sie ein, was in der Datei mit der Endung `.pub` steht. Die andere Datei bleibt bei Ihnen. Niemand braucht sie, auch wir nicht.
3. **Verbinden.** Über den Schlüsseln steht der Befehl zum Verbinden, zum Beispiel `ssh shop@203.0.113.10`. Wählen Sie in Ihrem Programm SFTP. Was vor dem `@` steht, ist der Benutzer, was dahinter steht, der Server. Als Anmeldung wählen Sie die Datei mit dem Schlüssel.
4. Beim ersten Mal zeigt das Programm den Fingerabdruck des Servers. Vergleichen Sie ihn mit dem im Panel.

Die Dateien der Website gehören in den Ordner `sites`, dort in den mit dem Namen der Website, und darin in `public`.

FTP ohne Verschlüsselung gibt es nicht: Unterwegs könnte jeder mitlesen.
