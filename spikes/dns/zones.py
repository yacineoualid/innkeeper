# SPDX-License-Identifier: AGPL-3.0-only
"""The records of a small site, as rrsets and as a zone file."""

RSA = "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAuGx5QhHlqPZ1Yl0JjXkWZyq3p0F8v1QxK5v7yQmV2n6J" * 5


def rrsets(zone, serial, address="192.0.2.10"):
    """Fully qualified names, types and contents; zone ends in a dot."""
    return [
        (zone, "SOA", [f"ns1.host.example. hostmaster.host.example. {serial} 10800 3600 1209600 3600"]),
        (zone, "NS", ["ns1.host.example.", "ns2.host.example."]),
        (zone, "A", [address]),
        (zone, "AAAA", ["2001:db8::10"]),
        ("www." + zone, "CNAME", [zone]),
        (zone, "MX", ["10 mx1.host.example."]),
        (zone, "TXT", ['"v=spf1 mx -all"']),
        ("_dmarc." + zone, "TXT", ['"v=DMARC1; p=quarantine"']),
        ("sel1._domainkey." + zone, "TXT", [f'"v=DKIM1; k=rsa; p={RSA[:200]}" "{RSA[200:392]}"']),
        ("autodiscover." + zone, "CNAME", ["mail.host.example."]),
        ("shop." + zone, "A", ["192.0.2.10"]),
    ]


def text(zone, serial, address="192.0.2.10"):
    return "".join(f"{n} 3600 IN {t} {v}\n" for n, t, vs in rrsets(zone, serial, address) for v in vs)
