# Ihre Domain führt noch nicht hierher
Subject: domains

Zu einem Server führt eine Domain über Einträge, die in der ganzen Welt nachgeschlagen werden. Nach einer Änderung dauert es einige Minuten bis zwei Tage, bis alle die neuen sehen. Also zuerst: Haben Sie in den letzten zwei Tagen etwas geändert? Dann warten Sie, und sehen Sie die Website mit einem anderen Gerät oder über das Netz Ihres Handys an.

## Wo Sie nachsehen

Öffnen Sie im Panel das Projekt und dort **Sites**. Neben jeder Domain steht, ob sie hierher zeigt. **Check DNS** fragt sofort noch einmal nach und sagt, zu welcher Adresse sie jetzt zeigt und zu welcher sie zeigen soll.

## Zwei Wege hierher

- **Die Nameserver.** Fügen Sie die Domain im Projekt unter **Domains** hinzu. Dort stehen dann zwei Nameserver. Tragen Sie sie dort ein, wo Sie die Domain gekauft haben, anstelle der bisherigen. Von da an ist alles zur Domain hier im Panel. Vergleichen Sie vorher die Liste der Einträge mit der beim alten Anbieter, vor allem wenn Sie mit dieser Domain E-Mails bekommen.
- **Ein Eintrag.** Soll das DNS bleiben, wo es ist, tragen Sie dort die Adresse ein, die unter **Sites** neben der Domain steht: als `A`-Eintrag für die Domain und für `www`.

## Wenn es noch immer nicht geht

- Gibt es einen zweiten Eintrag derselben Art, der woandershin führt? Nehmen Sie ihn heraus.
- Gibt es einen `AAAA`-Eintrag? Dann gehen viele Besucher dorthin. Führt er woandershin, nehmen Sie auch ihn heraus.
- Ist die Domain beim alten Anbieter signiert (DNSSEC)? Schalten Sie das dort ab, warten Sie zwei Tage, und ändern Sie die Nameserver erst dann.
- Ist Cloudflare dazwischen, mit der orangen Wolke? Dann sieht man deren Adressen und nicht unsere. Das kann richtig sein.
