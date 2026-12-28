#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Writes the bills and credit notes of a month as a table, for the books.

  bills.py 2027-01 > january.csv

INNKEEPER_URL  the panel's address, such as https://panel.example.com
INNKEEPER_KEY  a key of a program with Bills and payments: See, and nothing else

It needs Python 3.9 and nothing that does not come with it.
"""

import csv
import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request


def call(path, **query):
    """Asks for a path, and returns what comes back."""
    url = os.environ["INNKEEPER_URL"].rstrip("/") + "/api/v1" + path
    if query:
        url += "?" + urllib.parse.urlencode(query)
    request = urllib.request.Request(url, headers={"Authorization": "Bearer " + os.environ["INNKEEPER_KEY"]})
    while True:
        try:
            with urllib.request.urlopen(request, timeout=30) as answer:
                return json.load(answer)
        except urllib.error.HTTPError as e:
            if e.code == 429:  # too much at once: it says how long to wait
                time.sleep(int(e.headers.get("Retry-After", "5")))
                continue
            sys.exit(f"{path}: {json.load(e)['message']}")


def written(money):
    """Sums are whole numbers of the smallest unit, so that nothing is ever rounded."""
    units, decimals = int(money["units"]), money["decimals"]
    digits = str(abs(units)).rjust(decimals + 1, "0")
    text = digits[:-decimals] + "." + digits[-decimals:] if decimals else digits
    return ("-" if units < 0 else "") + text


def main():
    if len(sys.argv) != 2 or len(sys.argv[1]) != 7:
        sys.exit(__doc__)
    month = sys.argv[1]
    out = csv.writer(sys.stdout, lineterminator="\n")
    out.writerow(["number", "date", "kind", "customer", "currency", "net", "tax", "gross", "owed"])
    after = ""
    while True:
        page = call("/bills", after=after)
        for bill in page["invoices"]:
            # The newest come first. One without a day is not issued yet.
            day = bill.get("issuedOn", "")
            if day and day[:7] < month:
                return
            if day[:7] != month:
                continue
            # A credit note takes away.
            credit = bill["kind"] == "INVOICE_KIND_CREDIT_NOTE"
            sums = [written({**bill[k], "units": -int(bill[k]["units"]) if credit else bill[k]["units"]}) for k in ("net", "tax", "gross")]
            # No spreadsheet takes a name for a formula.
            name = bill["customerName"]
            name = "'" + name if name[:1] in "=+-@" else name
            out.writerow([bill["number"], day[:10], "credit note" if credit else "bill", name, bill["gross"]["currency"], *sums, written(bill["owed"])])
        if not page["more"]:
            return
        after = page["invoices"][-1]["id"]


main()
