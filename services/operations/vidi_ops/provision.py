"""Local one-time recovery account bootstrap; passwords never enter argv."""

import argparse
import getpass
import os

from .auth import Auth
from .store import Store


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "--database", default="/var/lib/vidi-operations/operations.sqlite"
    )
    parser.add_argument("--name", default="dev")
    args = parser.parse_args()
    password = getpass.getpass("Initial Operations password: ")
    confirmation = getpass.getpass("Repeat password: ")
    if password != confirmation:
        raise SystemExit("Passwords do not match")
    store = Store(args.database)
    Auth(store, "https://localhost", "localhost").bootstrap(args.name, password)
    os.chmod(args.database, 0o600)
    print(
        "Recovery account created. Register a passkey, then save and test offline recovery codes before enabling host actions."
    )


if __name__ == "__main__":
    main()
