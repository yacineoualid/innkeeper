# SPDX-License-Identifier: AGPL-3.0-only
"""Those whom a shop depends on, for the server checks: the tax offices of the EU, as VIES
answers for them (ADR-0046), and the European Central Bank with its rates (ADR-0047).

    tradeworld.py PORT FOLDER

It listens on this machine alone. A VAT number that ends in 1 is good, and one that ends in
2 is not. For one that ends in 3, nobody can say the first two times, and then it is good.
FOLDER/vies has what was asked, a line of JSON for each question.

For the bank, one euro is 1.25 dollars on each of the last ten days.
"""
import datetime, json, os, sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT, FOLDER = int(sys.argv[1]), sys.argv[2]
asked = {}


def vies(q):
    country, number = q.get("countryCode", ""), q.get("vatNumber", "")
    with open(os.path.join(FOLDER, "vies"), "a") as f:
        f.write(json.dumps(q) + "\n")
    asked[number] = asked.get(number, 0) + 1
    if number.endswith("3") and asked[number] <= 2:
        # So does the real one: with the status 200.
        return {"actionSucceed": False, "errorWrappers": [{"error": "MS_UNAVAILABLE"}]}
    good = number[-1:] in ("1", "3")
    return {
        "countryCode": country, "vatNumber": number, "requestDate": "2027-01-04T10:00:00.000Z", "valid": good,
        "requestIdentifier": "WAPIAAAA" + number[-4:] if good and q.get("requesterNumber") else "",
        "name": "FIRM NUMBER " + number[-3:] if good else "---", "address": "1 MAIN STREET\nSOMEWHERE" if good else "---",
    }


def ecb():
    today = datetime.datetime.now(datetime.timezone.utc).date()
    days = "".join(
        f'<Cube time="{today - datetime.timedelta(days=n)}"><Cube currency="USD" rate="1.25"/><Cube currency="GBP" rate="0.8"/></Cube>' for n in range(10)
    )
    return (
        '<?xml version="1.0" encoding="UTF-8"?><gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" '
        f'xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube>{days}</Cube></gesmes:Envelope>'
    )


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/ecb":
            self.send_error(404)
            return
        self.answer("text/xml", ecb().encode())

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        if self.path != "/vies":
            self.send_error(404)
            return
        self.answer("application/json", json.dumps(vies(json.loads(body))).encode())

    def answer(self, kind, out):
        self.send_response(200)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(out)))
        self.end_headers()
        self.wfile.write(out)

    def log_message(self, *_):
        pass


ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
