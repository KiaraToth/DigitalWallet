#!/usr/bin/env python3
"""Creates .env from .env.example with new random database passwords.

    python scripts/init-env.py

It never overwrites an existing .env. The three Compose passwords and the
passwords inside DATABASE_URL and OWNER_DATABASE_URL are the same two values,
so the same .env works for Docker Compose and, if you create the roles with
these passwords yourself, for a local PostgreSQL. Passwords are letters and
digits only, because they are placed inside URLs.

Needs only Python 3.
"""

import pathlib
import re
import secrets
import string
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
ALPHABET = string.ascii_letters + string.digits


def password():
    return "".join(secrets.choice(ALPHABET) for _ in range(24))


def main():
    target = ROOT / ".env"
    if target.exists():
        print(f"{target} already exists; leaving it as it is.")
        return 0

    postgres, owner, app = password(), password(), password()
    text = (ROOT / ".env.example").read_text(encoding="utf-8")
    text = re.sub(r"^POSTGRES_PASSWORD=.*$", f"POSTGRES_PASSWORD={postgres}", text, flags=re.M)
    text = re.sub(r"^WALLET_OWNER_PASSWORD=.*$", f"WALLET_OWNER_PASSWORD={owner}", text, flags=re.M)
    text = re.sub(r"^WALLET_APP_PASSWORD=.*$", f"WALLET_APP_PASSWORD={app}", text, flags=re.M)
    text = text.replace("wallet_owner:change-me@", f"wallet_owner:{owner}@")
    text = text.replace("wallet_app:change-me@", f"wallet_app:{app}@")
    if "change-me" in text:
        print(".env.example has a change-me this script does not know how to fill.", file=sys.stderr)
        return 1

    target.write_text(text, encoding="utf-8", newline="\n")
    print(f"Wrote {target} with new random passwords. It is ignored by git; keep it private.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
