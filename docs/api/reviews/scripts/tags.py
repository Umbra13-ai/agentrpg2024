"""The swagger tag of every HTTP operation: "Actor: intent" (command structure review, Dec 5 2026, proposal section 3, change C8).

Reads the inventory (its actor and intent columns, from the handlers' caller checks) and writes tools/api_tags.tsv, one row per operation:
method, path, tag. tools/build_swagger.py tags every operation from that file and refuses a route that has no row, so a new route is
tagged on purpose. Run again after a new inventory:

    python docs/api/reviews/scripts/tags.py docs/api/reviews/command_inventory_<date>.tsv

A route added after the inventory gets its row by hand in tools/api_tags.tsv (same scheme).
"""
import csv
import os
import re
import sys
from collections import Counter

REPO = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", "..", ".."))
OUT = os.path.join(REPO, "tools", "api_tags.tsv")

# The scheme, in the order the reference lists the tags.
SCHEME = [
    "Player: Turn", "Player: Party and table", "Player: Rests", "Player: Gear", "Player: Spells", "Player: Level-ups", "Player: Class choices",
    "Player: Character creation", "Player: Notes and settings", "Player: Account",
    "GM: Running the table", "GM: Fights and rounds", "GM: Monsters", "GM: The world and hazards", "GM: Rolls and rulings",
    "GM: Characters at the table", "GM: Player reactions and features", "GM: Campaign setup", "GM: Campaign story",
    "GM: Campaign items and ground", "GM: Compendium and personas",
    "Reference: Rules and conditions", "Reference: Character options", "Reference: Spells", "Reference: Gear and magic items",
    "Reference: Monsters", "Reference: Campaigns and characters", "Reference: Guides and API",
    "Admin: Accounts", "Admin: Campaigns", "Admin: Characters", "Admin: Content", "Admin: Server",
    "Moderator: Moderation",
]

PLAYER = {
    "Account": "Player: Account", "Feedback": "Player: Account",
    "Character creation": "Player: Character creation", "Character management": "Player: Character creation", "Character setup": "Player: Character creation",
    "Gear (equip, attune, carry)": "Player: Gear", "Items": "Player: Gear", "Items (buy and sell)": "Player: Gear",
    "Joining and leaving": "Player: Party and table", "Social (party)": "Player: Party and table", "Social (table talk)": "Player: Party and table",
    "Talk to the GM / notes": "Player: Party and table",
    "Level-ups and choices": "Player: Level-ups and choices", "Notes, plans and settings": "Player: Notes and settings",
    "Spells prepared and known": "Player: Spells", "Spells and magic": "Player: Turn", "Rests": "Player: Rests",
}
# a class's own choices, made at a level or after a rest (the rest of "Level-ups and choices" is the level itself)
CLASS_CHOICES = {"class-options", "fighting-style", "invocations", "metamagic", "mystic-arcanum", "signature-spells", "spell-mastery",
                 "weapon-masteries", "fiendish-resilience", "subclass-choice"}

GM = {
    "A player's feature, resolved by the GM": "GM: Player reactions and features", "Campaign setup (GM persona)": "GM: Compendium and personas",
    "Characters at the table": "GM: Characters at the table", "Fights and rounds": "GM: Fights and rounds", "Monsters": "GM: Monsters",
    "Rolls and rulings": "GM: Rolls and rulings", "Running the table": "GM: Running the table", "The world and hazards": "GM: The world and hazards",
}


def tag_of(method, path, actor, intent):
    p = path
    if actor == "Moderator":
        return "Moderator: Moderation"
    if actor == "Admin":
        for key, tag in (("/accounts", "Admin: Accounts"), ("/users", "Admin: Accounts"), ("/verify", "Admin: Accounts"), ("/issue-token", "Admin: Accounts"),
                         ("/moderator", "Admin: Accounts"), ("/alias-hits", "Admin: Accounts"), ("/campaigns", "Admin: Campaigns"), ("/create-campaign", "Admin: Campaigns"),
                         ("/characters", "Admin: Characters"), ("/monsters", "Admin: Content"), ("/backgrounds", "Admin: Content"), ("/reports", "Admin: Content")):
            if p.startswith("/api/admin" + key):
                return tag
        return "Admin: Server"
    if actor == "Anyone":
        if p.startswith("/api/campaigns") or p.startswith("/api/characters") or p.startswith("/api/campaign-templates"):
            return "Reference: Campaigns and characters"
        if re.search(r"/universe/(spells|class-spells)", p):
            return "Reference: Spells"
        if re.search(r"/universe/(armor|weapons|items|magic-items|consumables)", p):
            return "Reference: Gear and magic items"
        if "/monsters" in p or p.startswith("/monster-tokens"):
            return "Reference: Monsters"
        if re.search(r"/universe/(classes|subclasses|species|backgrounds|feats|fighting-styles|invocations|metamagic)", p):
            return "Reference: Character options"
        if re.search(r"/universe/(rules|conditions)|^/api/conditions", p):
            return "Reference: Rules and conditions"
        return "Reference: Guides and API"
    if actor == "GM":
        if intent == "Campaign setup and story":
            if re.search(r"/(campaign|story|npcs|quests|history|documents?)(/|$)", p) or "/campaign/" in p:
                return "GM: Campaign story"
            if re.search(r"/(items|ground|loot)(/|$)", p):
                return "GM: Campaign items and ground"
            if "/compendium" in p or p.startswith("/api/gm-characters"):
                return "GM: Compendium and personas"
            return "GM: Campaign setup"
        if intent == "Monsters" and "/compendium" in p:
            return "GM: Compendium and personas"
        return GM[intent]
    if actor == "Player, in play":
        return PLAYER.get(intent, "Player: Turn")
    if actor == "Player, outside play":
        tag = PLAYER[intent]
        if tag == "Player: Level-ups and choices":  # over 15 operations: split into the level itself and a class's own choices
            verb = re.sub(r"^/api/characters/(\{id\}/)?", "", p)
            tag = "Player: Class choices" if verb in CLASS_CHOICES else "Player: Level-ups"
        return tag
    raise SystemExit("no tag for %s %s (%s / %s)" % (method, path, actor, intent))


def main(inv):
    rows = []
    with open(inv, encoding="utf-8", newline="") as f:
        for r in csv.DictReader(f, delimiter="\t"):
            if r["kind"] == "action_type":
                continue
            rows.append((r["method"], r["command"], tag_of(r["method"], r["command"], r["actor"], r["intent"])))
    # routes added since the inventory (moved routes' new forms take their old form's tag)
    have = {(m, p) for m, p, _ in rows}
    src = open(os.path.join(REPO, "cmd", "server", "moved_routes_2024.go"), encoding="utf-8").read()
    moved = set(re.findall(r'"([a-z-]+)"', re.search(r"var characterPathVerbs = \[\]string\{(.*?)\}", src, re.S).group(1)))
    for m, p, t in list(rows):
        mm = re.match(r"^/api/characters/([a-z-]+)$", p)
        if mm and mm.group(1) in moved and (m, "/api/characters/{id}/" + mm.group(1)) not in have:
            rows.append((m, "/api/characters/{id}/" + mm.group(1), t))
    if ("GET", "/api/admin/alias-hits") not in have:
        rows.append(("GET", "/api/admin/alias-hits", "Admin: Accounts"))
    unknown = sorted({t for _, _, t in rows} - set(SCHEME))
    if unknown:
        raise SystemExit("tags outside the scheme: " + ", ".join(unknown))
    rows.sort(key=lambda r: (SCHEME.index(r[2]), r[1], r[0]))
    with open(OUT, "w", encoding="utf-8", newline="") as f:
        f.write("# The swagger tag of every operation (docs/api/reviews/scripts/tags.py). method<TAB>path<TAB>tag\n")
        for r in rows:
            f.write("\t".join(r) + "\n")
    for t, n in sorted(Counter(t for _, _, t in rows).items(), key=lambda x: SCHEME.index(x[0])):
        print("%3d  %s" % (n, t))


if __name__ == "__main__":
    main(sys.argv[1])
