# Upload many files
Subject: data

For a few files, the panel is enough: open the project, then **Files and access**, and **Browse files**. You can drop files on the list. Folders do not work there.

For a whole website, take a program for SFTP, such as FileZilla or WinSCP. There is no password. In its place, you have a key, which is a file on your computer.

1. **Make a key.** If you have one, go on with the next step. On Windows, Mac and Linux, open a terminal and enter `ssh-keygen -t ed25519`. Confirm the questions. That makes two files. The one that ends in `.pub` is the public one.
2. **Add it here.** In **Files and access**, under **SSH and SFTP**, choose **Add a key**. Paste what is in the file that ends in `.pub`. The other file stays with you, and nobody needs it, we neither.
3. **Connect.** Beside the keys stands the command for connecting, such as `ssh shop@203.0.113.10`. In your program, choose SFTP, and enter what is before the `@` as the user and what is after it as the server. As the way to sign in, choose the key file.
4. At first, the program shows the server's fingerprint. Compare it with the one in the panel.

The website's files belong into the folder `sites`, there into the one with the name of the site, and into `public`.

FTP without encryption is not offered: everybody on the way could read along.
