#!/usr/bin/env python3
"""Plugin mínimo: recebe {"fields": {...}} na entrada e devolve um objeto JSON na saída."""
import json, sys

req = json.load(sys.stdin)
print(json.dumps({"texto": req["fields"]["texto"][::-1]}))
