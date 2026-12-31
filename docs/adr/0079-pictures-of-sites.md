# 0079. Pictures of sites, drawn by the browser, and what a broken site says

- **Status**: Accepted (2026-12-31). The owner has seen the screens and the rules, and said to build them as drawn.
- **Date**: 2026-12-31

## Context

The first page of the [new interface](../ui-plan.md) shows a customer's sites with a small picture of each. People know their site by how it looks, and not by the name that it has here. Decision D6 of the plan says how: the visitor's own browser draws it, in a locked frame.

A picture made on the server needs a browser there. That is 300 MB of programs with a hole each month, which would open every page that a customer has. A service elsewhere would learn of each site, and of who looks at it.

And when a site does not work, its page is to say why, as far as the server knows.

## Decision

### Which picture

1. **The site itself, small**, if it lets itself be framed. If it does not, **the picture that it names for links to it** (`og:image`). If it names none, **its icon**, on its colour, and without an icon the first letter of its name.
2. **A door without a light** stands for a site that nobody can see: it does not work, is closed or switched off, or its domain does not lead here yet.
3. **The server says which.** A browser does not tell a page that a frame was refused: it draws an error into it. So the agent reads each site's first page **once a day**, after its settings have changed, and only after it has answered well. It looks at `X-Frame-Options` and `frame-ancestors`, at `og:image`, the icon and `theme-color`, and at whether there is something to see without scripts, as none run in the frame. It reads at most 512 KB from the server's own edge, and follows the page only to the site's own names. With it, the agent says whether WordPress is in the site's folder, so that the first page can lead people into it without running the site's code.
4. **Only addresses at the site's own names count.** A picture on another server would tell that server who looks at the panel.
5. **The site itself is shown only if nothing was changed since it was read.** It may ask for a password by now, and the browser would ask whoever looks at the panel.

### Where it is drawn

6. **`/picture/<site>` is a page of the panel with nothing else in it.** The panel's pages put it in a frame, and only it has the site in one. Its policy allows the one name that the site has. The policy of the panel itself stays as it was: nothing from elsewhere.
7. **Both frames are locked** (`sandbox=""`). No script runs, no form is sent, nothing opens or leads away, and nothing can be clicked or reached with a key. The site gets no cookie, and not the address of the panel. This was tried with Chromium before it was built.
8. **It asks who it is**, as every call does. Whoever may not see a site does not see its picture.
9. **It is no page view**: the browser says that it is for a frame ([ADR-0077](0077-page-views.md)).
10. **A colour that a site names is taken if white can be read on it.** For all others there are twelve, chosen by the name.

### What a broken site says

11. **`ExplainSite`** says what the server got when it asked the site, since when, and for a PHP site the last error in its log: *PHP Parse error: syntax error, unexpected token "}" in sites/shop/public/functions.php on line 41*, with the file apart, so that it can be opened. An error from long before the trouble is none of it. If the server does not answer, the rest is said all the same.
12. **No address of a visitor is in it**, although the log's line has one.
13. What was changed shortly before stands beside it, from [what happened lately](0078-what-happened-lately.md).

## Consequences

- A picture costs the server one visit of the first page for each time that somebody looks at it, and one a day besides. The page cache answers most of them.
- A site whose content comes from scripts alone, as many apps are, has its picture for links or its icon. So does one that forbids frames, and that is what careful sites do.
- What a site shows only to those who are signed in is not in the picture.
- A site that Innkeeper is not to look after has its letter, or what was read before.
- The root agent reads a page that a customer wrote. It goes from one tag to the next with Go's own parser and keeps five short values, which the control plane checks again.

## Alternatives considered

- **A picture made on the server**, with a browser in a cage. It would be there for each site, and look the same for everybody. It is a large program that opens hostile pages, on each server or on one that then sees all of them. It can come later, as an app of its own, if many sites forbid frames.
- **A service for pictures.** It would hear of each site and each look.
- **The site in a frame of the panel's own page.** Then the policy of the panel would have to allow frames and pictures from everywhere, for all of its pages.
- **A frame in which scripts run.** More sites would look right. A script in a frame can still ask for a full screen, make noise, use the processor, and find out that it is in a panel.
