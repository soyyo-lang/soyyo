#!/usr/bin/env python3
"""The smallest plugin: reads {"fields": {...}} from stdin and prints a JSON object."""
import json
import sys

fields = json.load(sys.stdin)["fields"]
if "text" not in fields:
    sys.exit("the field `text` is missing")  # any code but 0 is an error; stderr is the message
print(json.dumps({"text": fields["text"][::-1]}))
