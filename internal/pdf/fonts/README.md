# Fonts for papers

Noto Sans, version 2.015, from <https://github.com/notofonts/latin-greek-cyrillic>, under the SIL Open Font License 1.1 (`OFL.txt`). The files here have the letters of Latin, Greek and Cyrillic, punctuation and signs of currencies, and no hints: 105 kB each in place of 430.

They were made with [fonttools](https://github.com/fonttools/fonttools) 4.61.0 from the files `NotoSans/unhinted/ttf/NotoSans-{Regular,Bold}.ttf` of <https://github.com/notofonts/notofonts.github.io>:

```bash
pyftsubset NotoSans-Regular.ttf --output-file=NotoSans-Regular.ttf --no-hinting --desubroutinize \
  --layout-features='' --name-IDs='0,1,2,4,6,13,14' --drop-tables+=GDEF,GPOS,GSUB,DSIG,gasp,meta,STAT \
  --unicodes='U+0020-007E,U+00A0-024F,U+0259,U+02BB-02BC,U+0370-03FF,U+0400-052F,U+1E00-1EFF,U+2010-2015,U+2018-201E,U+2020-2022,U+2026,U+2030,U+2032-2033,U+2039-203A,U+2044,U+20A0-20C0,U+2113,U+2116,U+2122,U+2212'
```
