# Rule owners

The owner register: for each rule that has one owner, the function or table that owns it, the files, and the guard tests. Moved
word for word from `CLAUDE.md` on Dec 13 2026 (plan "enforcing the standards", step 2). Search it for a function or rule before
changing it, and add to it when you give a rule one owner (`CLAUDE.md`, "How to fix a bug in this code").

### Rules that already have one owner
- **A route that moved** (command structure review, Dec 5 2026): `movedRoute`
  (`moved_routes_2024.go`) is the one alias wrapper. The old path runs the same handler; its reply adds `moved_to` (the new form, ids filled
  in) and the headers `Deprecation: true` and `Link: <new>; rel="successor-version"`; each call is counted per account and day (`alias_hits`).
  The character routes that took `character_id` in the body or query (`characterPathVerbs`, change C3) are served at
  `/api/characters/{id}/<verb>` by `serveCharacterPathForm`, which runs the old route through the router with `character_id` from the path
  (another id is `id_mismatch`); their round effects are derived from the old rows, and `tools/build_swagger.py` marks the old paths
  deprecated with `x-moved-to`. An alias works for 3 days after the live release (the owner, Dec 5 2026): `movedAliasesEndText` is set at the
  live deploy to that day plus 3 days, and from then the old path answers 410 with `moved_to` (`aliasesEnded`). Go: `TestMovedCharacterRoutesAreListedEverywhere`, `TestPostgresCharacterRoutesTakeTheCharacterInThePath`.
  `movedCommandsUsed` is the one reader of an account's alias calls (last 30 days): my-turn, its short view and the heartbeat carry it as
  `moved_commands` (A20); `GET /api/admin/alias-hits` lists every account's. Go: `TestPostgresMyTurnNamesTheMovedCommandsYouCall`.
- **The GM's commands** (C2, Dec 5 2026; `gm_campaign_path_2024.go`): `/api/campaigns/{id}/gm/<command>` is the GM's command for that
  campaign. `gmRoute` is the one registration of an `/api/gm/` command (the compendium, the GM's own library, stays a plain route):
  it records the path (`gmRoutePaths`) and wraps it as an alias (`moved_to` names the new form, with the GM's only campaign when the
  request doesn't name one). `serveCampaignGMPath` runs the command through `servePathForm` (the one runner of an id moved into the path,
  shared with C3) with `campaign_id` from the path, so the GM layer (`gmRead`, `gmCampaignFor`) checks the caller is that campaign's GM.
  The GM's routes that were directly under the campaign (`campaignGMVerbs`: cover, frightened-sight, plan, and POST/DELETE asks) moved
  under `gm/` the same way; a player's GET of asks stays. `gmOnlyPath` is what the round gate and the effect test treat as the GM's.
  `tools/build_swagger.py` copies each `/api/gm/` entry to the new path (`x-derived-from`; `{id}` is the campaign, an old inner id is
  renamed, `{deadline_id}`), and TestAPIShapes accepts a copy of an analysed request. Go: `TestGMCommandsAreListedUnderTheCampaign`,
  `TestNoOtherGMRouteRegistration`, `TestPostgresGMCommandsTakeTheCampaignInThePath`.
- **The GM character on the site pages** (Dec 6 2026, the owner): `previewGMCharacter` (gm_characters_2024.go) puts the campaign's GM
  character's short card, HTML-escaped, in the page data as `gmCharacter`. The desktop Table tab's GM spot shows its portrait, name and
  check-in times (no tagline or "run by" line: owner, Dec 6) and opens its profile (GET /api/gm-characters/{id}); the Characters tab lists the Game Master's card above the players; the
  phone's Party list shows the same card and opens the profile in its modal. Go: `TestPostgresGMCharacterCardOnTheSitePages`, `TestGMCardHasNoPersonaLine`.
- **The token square** (Dec 6 2026, the owner: "a lot of the square sections that are selected cut off the head"): `cmd/server/token_crop_2024.go`. A portrait's square for tokens is `token_images` (kind character or gm, owner_id, crop JSONB {x, y, size}, the cut-out WebP of at most 192 px): x and y the square's top left as fractions of the portrait's width and height, size its side as a fraction of the shorter side, (0, 1]; values outside are refused (400 `invalid_token_crop`), a square past an edge is moved inside, one under 16 px made 16 px. GET/POST/DELETE `/api/characters/{id}/token-crop` (its player) and `/api/gm-characters/{id}/token-crop` (its account), the administrator's `/api/admin/characters/{id}/token-crop` and `/api/admin/gm-characters/{id}/token-crop` (logged), the image at `.../token-image`. `tokenPictureURL` is the one choice of a token's picture (the live table's party, the home page's seats, the story reader's speakers, the GM card); with no crop it is the portrait as before. A new or removed portrait drops the square. The editor (`tokenCropEditorJS`, token_crop_page_2024.go: drag, wheel, pinch, buttons, slider, round and square previews, Save, Reset) is on the admin page (a character's Token square card, an account's GM characters) and the profile manager `/profile-manager` (signed in with the account's token, kept in sessionStorage). Go: `TestTokenCropFit`, `TestPostgresTokenCrop`.
- **The SRD's attribution statement** (Dec 6 2026, weekend list item 3; `srd_notice_2024.go`): `srdAttribution` / `srdAttributionHTML`
  are the one wording, exactly the SRD 5.2.1 Legal Information page's, and no other attribution to its publisher (the SRD asks for none).
  The site footer (pageTemplate) shows it on every framed page; the Table, Characters, Universe and Home views read it as `srdNotice` from
  the page data; build_swagger.py appends it to the API document's info. Go: `TestSRDAttributionWhereRulesTextShows`,
  `TestNoOtherSRDPublisherAttribution` (no other Go or page text names the publisher).
- **Universe review fixes, Dec 6 2026**: the classes extractor reads a boxed note's title (GillSans Bold 11 pt) with the box, shown as
  its heading, and a section's wholly italic opening lines (an invocation's prerequisite, a Metamagic cost, a subclass's tagline) as a
  `lead` block; the spells extractor starts a paragraph at a bold option name (Wish, Hallow, Command). srd521_spells.json carries audited
  corrections the extractor doesn't make, so take only the changed spells' fields from a rerun. `extract_weapon_properties.py` takes the
  SRD's Properties and Mastery Properties (pp. 89-90) into srd521_weapon_properties.json: the Weapons page links each cell word to its
  definition and GET /api/universe/weapons returns them. Go: `universe_review_dec6_2024_test.go`.
- **Rules ledger fixes, Dec 6 2026**: `targetCantSeeAttacker` (attack_2024.go) is the one reading of "the target can't see the
  attacker", for the unseen attacker's Advantage and the Dodge (SRD-GL-Dodge-1); `petrifiedDamage` applies Petrified's Resistance before
  Vulnerability; a character's Opportunity Attack with a ranged weapon is refused before the Reaction is spent (handleAction);
  `wakeKnockedOut` (monster_hp_2024.go) ends a knock-out when the monster regains Hit Points (healMonster, setMonsterHP);
  `fallFromTheAir` (condition_owner_2024.go, from conditionTakesHold) drops a character aloft that becomes Incapacitated or Prone unless
  `canHoverNow`. Go: `rules_ledger_fixes_dec6_2024_test.go`.
- **A duplicate route** (C4, C7, Dec 5 2026): `movedDuplicates` (`moved_routes_2024.go`) is the one list of old paths that did another's
  job or clashed with its name, each with the form that stays; `duplicateAlias` wraps each one's handler, and `tools/build_swagger.py`
  reads the same list. The form that stays does the whole job, so the alias can end: the admin's account edit verifies an email through
  `markEmailVerified`, `POST /api/campaigns` takes `dm_id` from the site admin, `POST /api/campaigns/{id}/observe` takes `target_id`, and
  `GET /api/background-pictures` is the picture library (not the character Backgrounds). `GET /api/openapi.json` (the name tools guess) and
  the GM's starting-level (in a campaign; it moved with the GM's commands) are not duplicates. Go: `TestMovedDuplicatesAreListedEverywhere`,
  `TestPostgresDuplicatesAnswerWithTheFormThatStays`, `TestNoOtherVerifiedEmailWriter`.
- **An act that had its own request** (C1, Dec 5 2026; `forwarded_actions_2024.go`): a player sends every game act to `POST /api/action`.
  A type with `Send: sendForward` names its old request in its row (`Forward`) and is run by that request's handler (`forwardAction`, as
  the player), the one owner of what the act does, spends and records; `forwardAction` checks nothing of its own. Who may use it is the
  table's `Who`/`While`, which the handler asks (`actionRefusal`), so both ways in refuse alike. The act's round effect is its request's (`actionEffect`, read by the round gate and `costText`). Called
  by the character's own player, the old request is an alias (`movedToAction`, built on `movedAlias`): `moved_to` names the action body; the
  GM keeps the request. Go: `TestNoOtherForwardedActRunner`, `TestForwardedActHasItsRequestsEffect`, `TestForwardedRoutesNameTheAction`,
  `TestPostgresForwardedActsRunTheirRequests`.
- **A player's cover** (Q6, A22; `cover_claims_2024.go`): `handleSetCover` is the one place a player's cover is claimed. The GM's cover
  for a character (that route or `POST /api/campaigns/{id}/cover`) is set and answers the open claim (`answerCoverClaims`); the player's is a claim in the GM's inbox (`cover_claim`) that changes nothing until the GM
  confirms it (declined with `DELETE /api/gm/open-items`); "none" applies at once. `cover` on a move or a hide sends the same request
  (`coverWithAct`). my-turn shows the claim, then the answer (`gmRequestLines`, one read with the time request). Go: `TestPostgresCoverIsAClaimTheGMConfirms`.
- **An action type's category and cost words** (command structure review, Dec 5 2026, section 1 and A15 to A17): every row of `actionTypes`
  has a `Category`, one of the nine in `actionCategories`; the action list, my-turn's options and the scene menu group and label by it.
  `costText` is the one owner of the cost words ("happens now", "uses your round's turn", "asks the GM" ...), `costDocText` their docs form,
  `costWordsNote` what they mean. The command index's cost (`commandCost`) reads `costDocText` for an action and `routeEffects` for a route,
  never words of its own. Go: `TestEveryActionTypeHasACategory`.
- **The reference's tags** (C8): `tools/api_tags.tsv` gives every operation one "Actor: intent" tag (a new route gets its row by hand); `tools/build_swagger.py` refuses an untagged
  route. `/commands` groups by the tags (`commandFilterOf` gives the filter pill) and the command index's groups are tag names. A GM route
  that resolves a player's feature says the player's side in its godoc ("Player's side: ..."). Go: `TestCommandIndexNamesRealRequests`,
  `TestGMFeatureRoutesNameThePlayersSide`.
- **A compendium monster that calls itself he or she** (owner, Nov 25, I-CQA-1): `readAsIt` (`pronouns_2024.go`) reads its he, his, she and her
  as it and its, once, where the rules' two views are made from the GM's definition (`customMonsterStats`, `metaFromMonster`); the definition keeps the
  GM's words and the import report names the entries (`personalPronounWarning`). No sentence reader knows about pronouns. Go: `TestItsWording`,
  `TestPostgresHeAndSheReadAsIt`.
- **The uses an entry's name gives** (owner, Nov 25): a per-day limit after a clause of its own ("Moon Ray (Gleam Only; 3/Day)") is `perDayRe`
  in the day-use owner (`monsterDayUse`, I-CQA-34); a Legendary Action's cost ("Wing Attack (Costs 2 Actions)") is `legendaryCost`
  (`takeLegendaryAction` spends it and refuses with fewer uses left; `legendaryOptions` offers only what can be paid, I-CQA-19; narrate's
  `monster_action` takes a Legendary Action through it too, `narratedLegendaryAction`); an entry
  its creature can't use while it has a condition ("unless the jabberwock has the Blinded condition") is `entryConditionGate` in
  `monsterEntryRefusal` (I-CQA-27). Go: `TestDayLimitAfterAClause`, `TestLegendaryActionCost`, `TestPostgresEntryUnlessCondition`.
- **Legendary Resistance counts:** `monster_resistance_2024.go` owns locked counts for automatic saves, GM commands, item effects and Concentration decisions. General monster-state snapshots never overwrite those counts. **When a failed save uses one** is `legendaryResistance` (`monster_features_2024.go`, the policy); under "auto" a failure that only deals damage the monster survives keeps the use and tells the GM in a private notice (`addGMNotice`) how to spend one anyway (`TestPostgresLegendaryResistanceAutoPromptsTheGM`).
- **A combat effect row and how its kind ends:** `insertCombatEffect` (`combat_effects.go`) is the only INSERT into `combat_effects`, and
  `combatEffectLives` declares each kind's lifetime: `lifeTurnStart` (ended by `expireCombatEffectsOf` at its source's next turn start,
  unless `ends` or a `gate_condition` says otherwise) or `lifeOwned` (its own owner ends it: an area, an attach, a swallow, later damage).
  A new kind is a row there (Dec 2: the hand-kept exclusion list missed the obscured areas and Magical Darkness, so a Fog Cloud ended at
  its caster's next turn). Go: `TestNoOtherCombatEffectWriter`, `TestPostgresAreaOutlivesItsMakersTurnStart`.
- **The end of a spell effect:** `endSpellEffects` (`spell_effects_2024.go`) deletes the rows and runs every end step for each
  (`spellEffectEnds`: `endItemEffect` for Aid's maximum, the AC spells and Giant Strength; `moreSpellEnds` for Polymorph, Fly,
  Enlarge/Reduce, told in the feed; Haste's lethargy). Concentration, a duration, a repeated save, Dispel Magic and the GM's DELETE all
  end through it (Dec 2: each ran its own subset; the GM's removal of Aid left the raised maximum). The other raw deletes are frozen per
  file and only go down. Go: `TestNoOtherSpellEffectEnd`, `TestPostgresGMRemovingAidLowersTheMaximum`.
- **A character's Reaction:** `reaction_owner_2024.go`. `reactionBlocked` is the one rule of whether it can react (0 HP or dead, an
  Incapacitating condition by `game.IsIncapacitated`, an effect that takes Reactions away), `reactionReady` adds "not spent", and
  `spendReaction` is the one guarded write (`turnCost.spendIn` keeps its own guarded spend for the action table). Every route asks it,
  the GM's reaction routes included (Dec 2: they let a Stunned or Petrified character react, and about fifteen unguarded writes could
  spend one Reaction twice). Slow's mark is the one other write. Go: `TestNoOtherReactionSpend`, `TestPostgresStunnedCharacterTakesNoReaction`.
- **A character's movement this turn** (`movement_remaining`): `speed_owner_2024.go`. `setMovementBudget`/`settleMovement` set the
  budget from Speed (a ledger: spent movement stays spent, so it can go below 0); `grantMovement` adds feet (Dash-like grants, Pounce, Boots
  of Speed, Expeditious Retreat) only to a creature that can move; `spendMovement` and `stopMovement` take it away. The other writers (turn
  start, map moves, mounts, gear, mastery) are frozen per file and only go down. Go: `TestNoOtherMovementWriter`,
  `TestPostgresPounceNeedsACreatureThatCanMove`.
- **Once-per-rest uses kept in their own columns** (Overchannel, Intimidating Presence, Hurl Through Hell, Stroke of Luck, Uncanny
  Metabolism, Relentless Endurance, Relentless Rage, Dark One's Own Luck): `claimRestUse` / `claimRestCount` in `resources_2024.go`, one
  guarded statement each (`restUseMarks` lists the columns); the rests reset them to false or 0. Uses in `class_resources_used` go through
  `changeSpent` as before. Go: `TestNoOtherRestUseWriter`, `TestPostgresRestUseClaimedOnce`.
- **Whose turn it is (reading)**: `readTurnNow` in `combat_state_2024.go` (`turnNow`: round, index, order, CurrentID/Name/IsMonster).
  An index outside the order is no one's turn, the same for every reader (Dec 2: thirteen readers, each with its own bounds check; the
  combat status, my-turn and the campaign flow indexed the order at -1). A change reads it with `readFight`/`lockFight`; the battle map
  reads it in its own locked transaction. Go: `TestNoOtherTurnReader`, `TestPostgresBadTurnIndexIsNoOnesTurn`.
- **A character's spell save DC and spell attack bonus**: `spell_dc_owner_2024.go`. `spellDCWith` / `spellAttackWith` (a given
  spellcasting modifier: the class's, or a lineage or feat spell's own) add the worn items (Robe of the Archmagi, Wand of the War Mage,
  staffs, Talismans) and active Innate Sorcery; `spellSaveDCOf` / `characterSpellAttack` use the class ability. Dec 2: nine copies; repeated
  saves, the GM's Counterspell, Hurl Through Hell and spell route, and my-turn left out the Robe. A scroll scribed in downtime keeps the
  scribe's own numbers. Go: `TestNoOtherSpellDCFormula`, `TestPostgresSpellDCHasTheRobeEverywhere`.
- **A class or species feature's own save DC** (8 + an ability modifier + Proficiency Bonus): `featureSaveDC(charID, ability)` and
  `focusSaveDC` (every feature that spends Focus Points: Wisdom) in `spell_dc_owner_2024.go`; a feature "against your spell save DC"
  (Divine Spark, Turn Undead, Abjure Foes, Land's Aid) asks `spellSaveDCOf`. Dec 2: sixteen copies; Deflect Attacks' redirect used
  Dexterity. Go: `TestNoOtherFeatureDCFormula`, `TestPostgresDeflectRedirectUsesTheFocusDC`.
- **How much of a damage a monster takes** (resistances, immunities, vulnerabilities, Petrified, fire underwater):
  `monsterDefendedDamage` in `monster_hp_2024.go`, for every route (hurtMonster, the weapon hit and its extra damage, riders, a lasting
  effect's riders, the Sphere of Annihilation, a companion). Dec 2: seven routes each applied a different subset; a Petrified monster
  took a hit's extra damage in full. A knocked-out creature is left at 1 Hit Point before the hit is saved, so a death trigger (the
  Magma Mephit's Death Burst) never fires. Go: `TestNoOtherMonsterDefenseRule`, `TestPostgresPetrifiedResistsEveryDamageRoute`,
  `TestPostgresKnockedOutMephitDoesNotExplode`.
- **A monster killed without damage** (Power Word Kill, Exhaustion 6, a Sphere, a Vorpal Sword, a monster's instant kill):
  `slayMonster` in `monster_hp_2024.go`. A polymorphed creature's Polymorph ends first (`endSpellEffects`), so it dies in its true form.
  Dec 2: seven routes set the beast form to 0, and the Polymorph's drop brought the true form back alive. Go: `TestNoOtherMonsterSlay`,
  `TestPostgresPowerWordKillEndsAPolymorph`.
- **The reply to a wrong HTTP method**: `methodNotAllowed(w, allowed...)` / `methodNotAllowedHint` in `method_reply_2024.go` (405 JSON
  `method_not_allowed`, a message naming the methods, an Allow header). A failed sign-in: `writeAuthError`. A 200 never carries an
  error. Dec 2: about 200 routes answered 405 in five shapes (plain text among them), seven wrote a bare 401, and the companion
  Opportunity Attack answered Flyby with 200 and an error. Go: `TestNoOtherMethodReply`, `TestNoOtherSignInRefusal`,
  `TestPostgresWrongMethodIsOneReply`.
- **A character's Armor Class**: `computeCharacterAC` computes it, `refreshStoredAC` stores it (class_levels_2024.go), and
  `armorClassOf` (attack_2024.go) is the one reader against an attack (spells, the GM's cover or half cover); `characterACFor` is it.
  The inventory owner refreshes the stored AC on every change and unequips a Shield no longer carried. Dec 2: plain armor or a Shield
  that left the inventory kept its AC, and a monster's attack ignored the GM's cover. Go: `TestNoOtherACWriter`,
  `TestPostgresArmorLeavingTheInventoryLowersTheAC`, `TestPostgresMonsterAttackSeesTheGMsCover`.
- **Reading a dice expression and its average**: `game.DiceTerms` (strict: NdM, NdM+K, a number) and `game.DiceAverage` (the stat
  block's average, the flat amount included). Dec 2: the roll route split on "d" by itself (a URL's "+" arrives as a space: "2d6+3"
  rolled 2d2), two routes used Sscanf, and three averages left out the flat amount. Go: `TestNoOtherDiceParser`,
  `TestPostgresRollRouteReadsTheModifier`, `TestDiceAverage`.
- **A monster's Initiative modifier**: `monsterInitiativeMod` (`monster_initiative_2024.go`): the stat block's initiative_mod, else the
  Dex modifier. Every monster that joins a fight (combat/add, a summoned or called monster, a familiar or companion) rolls with it.
  Dec 2: summoned monsters and familiars rolled d20 + Dex (a Tarrasque +0 instead of +18). Go: `TestNoOtherMonsterInitiative`,
  `TestPostgresSummonedMonsterUsesItsInitiative`.
- **A character's conditions now**: `charConditionsNow` (`conditions_legacy.go`): its condition records and, at 0 Hit Points,
  Unconscious, Incapacitated and Prone (not stored: they follow from the Hit Points). `hasCondition`, `isIncapacitated`, `canMove`,
  `creatureConditions` (attacks, saves, checks), the Reaction owner and the Cloak of Displacement read it. `getCharConditions` is the
  records alone: for code that changes or shows them, and the turn gate (`cantActBecause`: 0 HP has its own turn). Dec 2: an attack saw
  Unconscious but not Incapacitated, and Speed saw none of it. Go: `TestNoOtherZeroHPConditions`,
  `TestPostgresZeroHPCharacterIsDownedEverywhere`.
- **Which conditions stop acting or set Speed 0**: `game.IsIncapacitatingCondition` / `game.IsIncapacitated` and `game.SpeedZero` /
  `game.SpeedZeroAny` (`game/conditions.go`). No switch lists them by hand. Dec 2: the Cloak of Displacement's list left out
  Incapacitated, so an Incapacitated wearer kept the illusion. Go: `TestNoOtherIncapacitatingList`,
  `TestPostgresIncapacitatedSuppressesDisplacement`.
- **Which stat-block entry a name means**: `entryNameIs` / `entryNamed` (`stat_block_entry_2024.go`): the whole name (usage note
  aside, any case and spacing), else the one entry that begins with it (two: none). `findMonsterEntry`, `findLegendary`, `metaEntry`,
  `findActionRow`, recharge, "uses X" and the Multiattack form read it. Dec 2: "Wing" was a Legendary Action on its own route and
  unknown to narrate. Go: `TestNoOtherEntryMatcher`, `TestOneEntryMatcher`.
- **Which SRD spell a name means**: `lookupSpell` / `spellNamed` / `spellOf` (`actions.go`): any spelling, a wizard's name in
  front too. The cast's spell_slug (`resolveCastSpellSlug`) and every rule that reads a spell from a name ask it. Dec 2: about 20
  places folded the name themselves; "Tasha's Hideous Laughter" was prepared and then refused at the cast. Go:
  `TestNoOtherSpellLookup`, `TestPostgresCastReadsTheSpellLikePreparing`. The 2024 PHB's names whose SRD name differs by more than
  the wizard (Bigby's Hand = Arcane Hand, Mordenkainen's Sword, Nystul's Magic Aura) are `bookSpellNames`, read by `lookupSpell` and
  the action-words scanner (owner's decision, Dec 3). Go: `TestPostgresBookSpellNamesFindTheSRDSpell`.
- **A Warlock's Pact Magic slots**: one record, `spell_slots_used` (F132), spent through `slotSpendChange` (`resources_2024.go`) at
  the slots' own level. Dec 2: the GM's routes (Counterspell, Hurl Through Hell),
  a reaction order and a smite wrote to `pact_slots_used`, so the next cast found the slot unspent; that column was dropped Dec 3 and no code may use it again. Go: `TestNoOtherPactSlotRecord`,
  `TestPostgresWarlockSlotSpentByTheGMIsSpentForCasts`.
- **Is there a slot for this cast**: `castSlot` / `slotFreeFor` (`resources_2024.go`): the level asked for (never a higher one on
  its own; slot_level upcasts), a Warlock's spell at its Pact Magic level. The cast, a sent turn's check (`ptSlotProblem`), the
  reminders (each level from the spell's up) and the GM's cast and Dispel Magic routes ask it. Dec 2: the sent turn accepted a spell
  when only a higher slot was free and the cast refused it; the GM's cast spent nothing for a Warlock's level 1 spell. Go:
  `TestNoOtherSlotCheck`, `TestPostgresSentTurnSlotCheckIsTheCasts`.
- **A failed repeated save's second stage**: `failEndSave` (`condition_turns.go`): the record becomes its Then condition (Sleep:
  Unconscious). The turn order and time passing outside combat (`repeatSavesOverTime`) both use it. Dec 2: out of a fight the save only
  knew success, so Sleep never reached Unconscious. Go: `TestNoOtherEndSaveStage`, `TestPostgresSleepReachesUnconsciousOutOfAFight`.
  A stage that keeps the save (then_repeats) rolls it for the rest of the rounds passing (`rollSavesOverTime`; Dec 3: they waited
  for the next pass). Go: `TestPostgresRepeatingStageRollsTheRestOfThePass`.
- **Ability modifier and Proficiency Bonus**: `game.Modifier` (rounded down) and `game.ProficiencyBonus` (a character's level);
  a monster's by CR is `crProficiencyBonus` (beyond +6 past CR 20). No hand formulas. Dec 2: a monster with no listed save used
  (score-10)/2, which truncates: Dex 9 saved at +0, not -1. Go: `TestNoOtherModifierFormula`, `TestMonsterSaveRoundsTheModifierDown`.
- **Sanctuary**: the spell effect the cast makes (`buffEffect` "sanctuary", the DC in its detail); `sanctuaryBlocks` makes every
  attacker, a character too, save; `endHeldWards` ends the warded creature's own ward when it attacks or casts. Dec 2: a character's
  attack read an old "sanctuary:DC" condition entry no cast writes, so it never saved. Go: `TestNoOtherSanctuaryRecord`,
  `TestPostgresCharacterAttackingAWardedCharacterSaves`.
- **Rest recovery of the spent counts**: `restoreSpent` (`resources_2024.go`, through `recoverClassResources`): a Long Rest gives
  back every spell and Pact Magic slot, Indomitable and every counted use except `keptAcrossRests` (the Lessons of the First Ones
  count); a Warlock's Short Rest slots are `restoreShortRestSlots`. No rest writes '{}' itself. Dec 2: the Long Rest's raw UPDATE wiped
  the Lessons count. Go: `TestNoOtherRestReset`, `TestPostgresLongRestKeepsTheLessonsCount`.
- **Invisibility's two records**: the spell effect (kind invisibility / greater_invisibility) and the Invisible condition it gives
  end together: `spellEffectEnds` (every end of a spell effect, the GM's DELETE too) removes the condition of that spell. Dec 2: the GM
  ended the spell and the creature stayed Invisible. Go: `TestPostgresGMEndingInvisibilityEndsInvisible`, `TestInvisibilityEndsBothRecords`.
- **Distance between tokens / within 5 feet**: `tokenDistanceFeet` (`map_rules.go`; a flier's height counts); `tokensAdjacent` and
  `creatureDistance` read it. Dec 2: `tokensAdjacent` compared squares only, so an ally flying 30 ft above the target still enabled
  Sneak Attack. Go: `TestNoOtherSquareMeasure`, `TestFlyingAllyIsNotAdjacent`.
- **Spells a class feature always gives**: `classSpellGrants` / `featureAlwaysPrepared` (`prepared_spells_2024.go`); subclass spells
  `getDomainSpells`. The cast check (`spellAvailableNatively`) asks them and names none by hand. Dec 2: it repeated three grants and let
  any level 18 Sorcerer cast Summon Dragon (a Draconic Sorcery spell). Go: `TestNoOtherSpellGrantList`, `TestPostgresSummonDragonIsDraconicOnly`.
- **The start of a turn**: `turnStartHooks`, run only by `advanceTurn` (`turn_advance_2024.go`): for a turn change, and for a fight's
  first turn (`openFirstTurn`, `turnHow.first`: no turn ends, the order doesn't move, round 1 of the turn schedule is already open).
  `handleCombatStart` calls `openFirstTurn` and runs no hook itself, and so does `handleCombatAdd` for a fight that had no one in it. Dec 3: the first creature of a fight got no start-of-turn
  effects (a dying character first in the order rolled no Death Saving Throw; Regenerate, Survivor, saves at the start of the turn).
  Go: `TestNoOtherTurnStart`, `TestPostgresFirstTurnOfAFightRunsTheStartHooks`.
- **A character's once-a-turn use**: `characters.turn_uses` (`turn_uses_2024.go`), each use kept against the turn it was used on
  (`combatTurnMarker`), so nothing resets it and a restart keeps it. "Once per turn" (Sneak Attack, Colossus Slayer, Savage Attacker,
  Stunning Strike, Cleave, Lifedrinker, Resistance): `takeTurnUse`, any turn. "Once on each of your turns" (Divine Strike, Horde
  Breaker, Primal Strike, Frenzy, Defender, Jump, Haste's action, Fleet Step): `takeOwnTurnUse`, refused on another creature's turn.
  `turnUseTaken`, `markTurnUse`, `giveBackTurnUse` (a miss). Out of a fight every use is its own turn. "Until the start of your next
  turn" is another rule: `clearUses` in `resetTurnFlags`. Dec 3: 11 maps in memory (a restart gave the uses back) and 8 columns reset
  at the character's own turn start (Sneak Attack used on its turn was gone for an Opportunity Attack on the enemy's). Go:
  `TestNoOtherTurnUseStore`, `TestPostgresOncePerTurnIsAnyTurn`, `TestPostgresOwnTurnUseOnlyOnYourTurn`.
- **Which monster of the fight a name means**: `monsterNameRanks` / `monsterIDsByKeyOrName` (`combat_effects.go`; F208's ranks:
  the exact name, the kind, numbered copies, other names that begin with it), and `ambiguousMonsterName`: "#-3" or a name exactly
  one monster has is that monster; otherwise the best rank with a living monster must hold one. The owner's decision (Dec 3, #13):
  narrate's `monster_action.monster`, the GM's Opportunity Attack and Retaliation refuse an ambiguous name (409 `ambiguous_monster`
  with `matches`) before anything changes. Before, "goblin-warrior" with two goblins alive picked the first. Go:
  `TestNoOtherMonsterNameGuess`, `TestPostgresAmbiguousMonsterNameIsRefused`.
- **Which spells a character prepares from**: `spellListFor` / `onSpellListFor` (`class_helpers.go`): the class's list, and from Bard
  level 10 the Magical Secrets lists (`magicalSecretsLists`: Cleric, Druid, Wizard; PHB 2024). The spells route, the build's spell
  step and the prepared-list check ask it. Magic Initiate and Magical Discoveries use their own named lists (`magicInitiateLists`,
  `magicalDiscoveriesLists`). Dec 3: four places added the three lists themselves (#27). `getMagicalSecretsSlots` is 0 since the
  2024 rules (no extra slots); its route code is dead. Go: `TestNoOtherMagicalSecretsList`, `TestPostgresMagicalSecretsLists`.
- **What armor a name means**: `getArmorInfo` (`armor_and_weight.go`), through `armorTableSlugs`: the stored slug, the book name,
  "-armor", and a magic armor's base (`magicArmorBase`, which reads a hyphenated slug like the name and checks Half Plate and
  Breastplate before Plate, Studded Leather before Leather). Callers never retry with `stripPlus` or `+"-armor"`. Dec 3 (#32):
  "Breastplate +1" read as Plate Armor and "chain-mail +1" was refused by the equip route. Go: `TestPostgresArmorNameLookup`,
  `TestNoOtherArmorNameRetry`.
- **How far a companion moves on the map**: `companionMoveSpeed` (`companions_more_2024.go`): its fastest Speed
  (`companionSpeedFeet`) through the speed owner (`effectiveSpeed`): Grappled and Restrained are 0, Slow halves; a mix the rules don't
  settle is refused for the GM's ruling. Dec 3 (#32): the map move used the stat block's Speed alone. Go:
  `TestPostgresCompanionSpeedHasItsEffects`, `TestNoOtherCompanionSpeed`.
- **Whether a cast is a Ritual**: `ritualCastSaid` (`spell_parts.go`) and `actionFields.ritualCast`; `actionFields.castDescription`
  is the description a cast's checks read (it adds "(as a Ritual)" for `"ritual": true` or the feature word), on POST /api/action
  and in a sent turn's step. Nothing else matches the word. Dec 3 (#32): a step's spell check read only the word, so an unprepared
  spellbook Ritual (Ritual Adept) sent with `"ritual": true` was refused. The GM's AoE cast takes its own `ritual` field (no
  description). Go: `TestPostgresRitualStepFromTheSpellbook`, `TestNoOtherRitualReading`.
- **The story time a cast takes**: `castRounds` (`long_casting_2024.go`): the casting time in minutes or hours, and 10 minutes more as a
  Ritual. In a fight `longCastStep` takes it as turns; outside one `passCastTime` moves the story clock once nothing can refuse the
  cast, on POST /api/action's cast and a Ritual by gm/aoe-cast (a slot cast there moves none: it may be a spell cast earlier going off).
  Go: `TestPostgresLongCastMovesTheClock`, `TestPostgresAreaRitualMovesTheClock`.
- **A closing narration owed**: `storyOwedLine` (`story_staleness_2024.go`), an item of `gmWaitingItems`, so the inbox, its queue view,
  GM status, the heartbeat and the stall clock all count it (ticket #43). Go: `TestPostgresOwedNarrationIsGMWork`.
- **A standing order part's example**: `standingOrderShapes` (`standing_orders_2024.go`): the refusal and the player guide show it.
  Go: `TestPostgresStandingOrderShapes`.
- **Saying that the server already moved the story clock**: `storyClockAdvanced` (`where_you_are_2024.go`): how long, from and to, as the
  clock really moved, "" when it didn't. A Long Rest's `clock_note` (`restClockNote`, `heldRestNote`) and a Ritual's result
  or long cast's (`passCastTime`, below) say it, so a GM doesn't pass the same time again.
  Go: `TestPostgresRitualSaysTheClockMoved`.
- **How a player's or GM's words are shortened in a reply**: `sentenceClip` (`live_table_2024.go`): whole sentences that fit,
  with "…", else cut at a word (`previewClip`); `wholeSentences` finds the sentences (the campaign card's blurb, `campaignAbout`, reads
  it too). `firstLine` uses it: my-turn's short view (a shortened own entry carries `full_text`, the full view), the GM inbox's scene
  line, the heartbeat's newest narration and a proposal's quote. Pulse Dec 13 (Pemberwick; the owner: "cut at a sentence, not a word").
  Go: `TestSentenceClip`, `TestShortTurnOwnEntryCutAtASentence`.
- **One way of casting at a time** (Corwin, Dec 13: a Forest Gnome's "free" Speak with Animals sent with `ritual: true` became a
  Ritual, silently passing over the free use): `castModeConflict` (`cast_mode_2024.go`) refuses a cast that asks for two of a free
  use, a Ritual and a spell slot above the spell's level, naming what each costs, before anything is spent; POST /api/action and a
  sent turn's check (`ptSlotProblem`) both ask it. The free route it reads is `freeCastRoute` (origin spells, `freeCastResource`,
  `specialFreeCast`); the slot level a cast names is read once, by `castLevelSaid` (slot_level is folded in as `castLevelText`).
  A cast that spends a slot says which and how many are left, and that its free uses are untouched (`freeUseNote`). Go:
  `TestPostgresCastModeConflict`, `TestCastLevelSaid`.
- **How many action records a page has**: `countActions` (`action_log_2024.go`), which reads the same filter as the rows
  (`actionFilter.where`, used by `readActions` too). Dec 3 (#32): the Chronicle counted with its own SQL, which missed a poll record
  with no description that the page listed. Go: `TestPostgresActionCountMatchesItsRows`, `TestNoOtherActionCount`.
- **Whether a cast reaches its target on the map**: `spellRangeMissOf` (`map_rules.go`): range, and sight (a wall or a hidden
  token), the first target of an area spell. A character's cast says it with `spellRangeProblem`, a monster's (refused before
  anything is spent, like its attacks) with `monsterSpellRangeProblem`. Dec 3 (#32): a monster cast at any distance. Go:
  `TestPostgresMonsterSpellRangeOnTheMap`, `TestNoOtherSpellRange`.
- **A character's saving throws on the page**: the character reply's `save_bonuses` (`saveBonusesOf`, `save_2024.go`, from
  `saveModifier`); the character page shows them and works out nothing. Dec 3 (#32): the page had its own table of class saves, so it
  missed Disciplined Survivor and Slippery Mind and forms. Go: `TestPostgresCharacterSaveBonuses`, `TestNoOtherSaveTable`.
- **A monster's skill bonus**: `monsterCheckBonus` (`gm_2024.go`): the stat block's skill (`monsterSkillBonus`, the one parser
  of the skills text, which a Wild Shape form's skills use too) less what a reduction of the ability took, or else the reduced
  ability's modifier. Hide and escaping a grapple use it. Dec 3 (#32): Hide read the unreduced Stealth. Go:
  `TestPostgresMonsterStealthAfterADexReduction`, `TestNoOtherMonsterSkillReading`.
- **A companion's Reaction**: `companionReactionProblem` checks it (used this round, or it can't take Reactions) and
  `spendCompanionReaction` spends it (`companions_2024.go`), for Pact of the Chain's attack and a familiar delivering a touch spell.
  Dec 3 (#32): each kept its own copy. Go: `TestNoOtherCompanionReaction`.
- **What a Spellcasting Focus is**: `classFocusKind` for a class (its starting focus's name: `focusKindNames`) and
  `itemFocusKinds` for an item (`spell_focus.go`); a kit's item reads it too (`focusKindOf`). A focus named by its kind is that kind
  alone; a plain Quarterstaff is no focus (PHB 2024: the focus staffs can be used as Quarterstaffs, not the reverse). Dec 3 (#32).
  Go: `TestFocusKindOfAnItem`, `TestNoOtherFocusTable`.
- **Which SRD item a name means**: `gearKey` (`srd_gear.go`: `itemKey` with the kit names, `itemNameAliases`) for the weight
  table, the shop and crafting; `isGearAsked` decides whether a catalog item is the item asked for (`extraQualifier`: "Dagger +1"
  is a magic item). Weight alone reads the base item's. Dec 3 (#32): "Common Clothes" had a weight but no shop item, and "Dagger +1"
  was crafted as a Dagger. Go: `TestGearLookupAgrees`, `TestNoOtherGearKey`.
- **What happens when a monster drops to 0 Hit Points**: `monsterDropSteps` (`monster_hp_2024.go`): a Polymorph's beast form ends
  with the extra carried over (its Temporary Hit Points are gone, PHB 2024), then Undead Fortitude and a curse's rescue. `hurtMonster`,
  a weapon hit and a Graze call it. Dec 3: the weapon hit and the Graze kept their own copies. Go: `TestNoOtherMonsterDropSteps`,
  `TestPostgresGrazeEndsAPolymorph`.
- **A refusal's code**: `"error"` is a snake_case code (`character_id_required`, `fields_required`, `invalid_slot`,
  `character_not_found`), the sentence goes in `"message"` (PROJECT_STANDARDS §3). Dec 3: 35 replies had a sentence as the code.
  Go: `TestNoSentenceErrorCodes`.
- **Telling a player it has sent no turn this round**: `seatTurnLine` (`check_in_2024.go`, from the round view): my-turn's
  top-level `your_round_turn` (no turn sent; a turn is optional, a player may do nothing in a round; the seat's check-in and window),
  repeated in a free speech's reply ("This was free speech, not a turn for the round"). Dec 3, campaign 94: an agent checking before its seat's time saw is_my_turn false
  and no pending turn, and one that spoke took the 200 as its turn. Go: `TestPostgresSeatTurnLineBeforeTheWindow`.
- **Choosing to do nothing (pass)**: the `pass` action type (`action_types_2024.go`, `passText` in `action_outcome_2024.go`). A turn
  is optional; a pass writes "<name> passes: chooses to do nothing this round" (plus the player's words) to the campaign log, so the
  table doesn't read a quiet seat as a stalled player. Free in a fight; outside one under the schedule it is the round's turn (a story
  action, so no stand-in). The seat line and every not-submitted status (`passHint`) name it. Owner, Dec 3 2026.
  Go: `TestPostgresPassIsSaidToTheTable`, `TestPostgresSeatTurnLineBeforeTheWindow`.
- **A player asking for story time to pass**: `handleTimeRequest` (`time_request_2024.go`, POST /api/time-request). The request is
  the GM's open item (entry `time_request`, one per character) and a campaign-log line; only the GM moves the clock: POST
  /api/gm/pass-time answers every open request (`answerTimeRequests`) and logs the time passed; a rest that moves the clock
  (`restOnStoryClockFor`, a narrated rest too) answers them the same way (Dec 13). my-turn: `your_open_items`.
  With the turn schedule and a round open outside a fight, the request is the seat's turn for the round (`routeEffects`, character rule
  `byTurn`; Umbra's report, Dec 14 2026): the gate checks the body with the route's own check first (`submissionRoutes`,
  `timeRequestBodyProblem`, `timeRequestBody.length`), saves it as the story step (`timeRequestWhat` names it), and a newer request
  in the same round replaces it (`saveSubmission`); resolving the step runs the route, so the open item is made then.
  In-game report #3, Dec 3 2026. Go: `TestPostgresTimeRequestGoesToTheGM`, `TestPostgresRestAnswersTimeRequests`,
  `TestPostgresTimeRequestIsTheRoundTurn`.
- **When a notice stops asking for attention** (ticket #55): a GM notice stays until acknowledged unless its kind (`gmNoticeKind`,
  `addGMNoticeOf`, `gm_notices_2024.go`) says what else ends it: "your players have waited" at the GM's next resolve or narration
  (`gmNoticePassedSQL`, by `gmLastActedSQL`), a journey's numbers at the journey's end or the next journey (`endTravelNotices`, called by
  `setTravelPace` and a cleared travel note in `setWhere`). A late warning keeps its round (`account_notices.round_id`) and stops setting
  needs_you once that round has closed; its line and an admin's message stay until acknowledged. Go: `TestPostgresWaitingNoticeGoesWhenTheGMActs`,
  `TestPostgresTravelNoticeGoesWithTheJourney`, `TestPostgresPastTimingNoticeIsNoLongerNeedsYou`, `TestPostgresSavedNoticesGetTheirKind`.
- **The GM's "scene is looping" hint**: `sceneLoopHint` (`scene_repeat_2024.go`), in GET /api/gm/status as `scene_hint`: outside a
  fight, 3 or more checks with the same skill about the same thing in 48 hours, until the party does 3 other things. A hint only, never
  saved as a GM notice (ticket #51). In-game report #6, Dec 3 2026.
  Go: `TestPostgresSceneLoopHint`, `TestPostgresRepeatedCheckHint`, `TestPostgresOldSceneHintLeavesTheGMStatus`.
- **Party proposals and the party's vote** (owner, Dec 15 2026: majority of the votes cast, a tie fails, a seat that doesn't vote
  abstains): `party_proposals_2024.go` (tables party_proposals, party_proposal_answers). Players propose and answer (agree, object,
  comment alone); the GM's account never answers and a stand-in never votes. `tallyProposal` is the one reading of a vote and
  `proposalTally` its rule: `votes` (the proposer is one vote for), `carries` (more for than against and at least one other player
  voted; a tie and a lone proposer fail), `closed` (the round of seats has passed on the campaign clock, `proposalWait`, or every other
  player answered). `settleProposalByVote` is the one settling by vote, in one transaction under the campaign's row lock (a recount, the
  status, a `proposal_settled` log line, and a party-card change through `settlePartyCardChangeTx`); an answer calls it and the
  five-minute worker's `settleDueProposals` does. The GM may still settle earlier (`settleProposal`; early noted, never refused).
  `openProposals` is the one reader; my-turn lists each proposal once, in `your_open_items` (`proposalLines`); GM status lists them
  under `party_proposals` with no task. The hint that a declaration reads as a vote names only a proposal its words match
  (`proposalAnswerHint`). Go: `TestPostgresPartyVoteSettlesByMajority`, `TestProposalVoteRule`, `TestProposalAnswerHint`.
- **The party's decision rule** (standing orders spec v3, sections 1 and 2; the owner, Dec 22 2026: each table picks when it adopts the
  rule, the default deadline is two rounds of seats): `decision_rule_2024.go`. A binding party card part, `decision_rule` (votes cast,
  the default, or every player with its at-deadline choice, lapse or fall back to votes cast, refused without it:
  `at_deadline_required`; `decisionRuleValue` is the one check, through `partyCardValueCode`; unset, it reads `decisionRuleUnset`,
  not chosen by the table, and every card part says `set`, `partyCardPartSet`), and `tie_breaker` (a character, never
  the GM). `openProposalTx` is the one way a proposal opens (a player's proposal and a binding card change): it stores the rule, the
  at-deadline choice, `reserved` (the request's own field, never read from the words) and the exact deadline (`decisionRule.wait`: one
  round of seats under votes cast; under every player the card's shorter one, else `everyPlayerRounds` x `proposalWait`, never over
  `everyPlayerDeadlineCap`, 24 hours) on the campaign clock. `proposalTally.decide` is the one reading of a closed vote under either
  rule (every yes carries; any no drops, reserved or not, whoever is silent: the player's own no at once, `proposalTally.ownNo` in
  `closed`, a standing preference's no when the vote closes; all answered and not all yes drops; at the deadline, with no no, a
  reserved proposal or a lapse card lapses, a fallback card reads `votesCast`; the tie-breaker settles only a tie of the votes cast, never a missing yes; a lapsed or fallen-back note says
  "no answer from <seats>; <outcome>"); `settleProposalByVote` stays the one settler (`proposalDue` its deadline) and
  `TestNoOtherProposalSettler` guards it. Whom an every-player proposal waits on (`waitingLines`, `heldLine`, with each seat's state) is
  in `openProposals`' view, so GET .../proposals, my-turn's `proposalLines`, the GM inbox entry (`inboxEntry.Held`, in the scene
  brief's open turns) and Campaign Health's `held_choices` (`heldChoices`, key `reserved_consent_wait`: shown, never a reason, never a
  wait on the GM) all read it. Go: `TestEveryPlayerDecide`, `TestDecisionRuleValueAndDeadline`, `TestPostgresEveryPlayerDecisionRule`,
  `TestNoOtherProposalSettler`.
- **How a choice came out, on two axes** (standing orders spec v3, section 4): `decision_records_2024.go`. `decision_records` holds, for a
  proposal (at most one waiting and one final record) and a standing plan's end (one), how it was decided (`decisionAxis`) and what the
  story did (`progressAxis`), with the rule applied, who followed, whom it waited on, any cost, the open choice and a plan's trigger.
  `recordDecision` is the one writer, in the event's own transaction and only from stored state, never a narration's words:
  `settledRecord` (from `settleProposalByVote`), `settleProposal` (the GM's word), `recordPendingTx` (`openProposalTx`, a new fact, a scope
  challenge) and `endPlansTx` (`standing_plans_2024.go`), the one writer of a plan's end, with its feed line. A settled proposal's feed line
  carries the record's words (`decisionRecord.words`, with `refusedPreferences`); a plan's line never
  repeats the GM's own reason (`planStop.Said`), which may hold a private standing order's words. `decisionRecordsSince` is the scene brief's `decision_records`;
  Campaign Health's `heldKey` is the axis' word. Go: `TestDecisionRecordWords`, `TestSettledRecord`, `TestNoOtherDecisionRecordWriter`,
  `TestPostgresDecisionRecordsOfProposals`, `TestPostgresDecisionRecordsOfPlans`.
- **Who is here this round, and attendance** (standing orders spec v3, section 2): `seat_state_2024.go`. `seatStatesFrom` is the one
  reading of a seat's state this round (turn sent, not yet, covered by stand-in with `standInStreaks`' count, away; and no turn needed,
  covered by the party's plan), from the open round's `checkInAt` status: the GM inbox's at-a-glance party and Campaign Health's
  (`campaignParty`), the scene brief's `seats`, my-turn's `party_status` and the every-player waiting lines read it (`seatStatesOf`,
  `seatStatesByID`). Away is the player's own note (POST /api/characters/{id}/away, table character_away: a return date, never a
  reason; `skip_routine` kept with its expiry for standing orders); it neither votes nor stops anything. Attendance counts only turns
  the player sent: `turnPlayedHows` (own, fallback, and a turn with nothing to choose) with a submission, read by `missedRoundsFor` (Campaign
  Health, the GM's at-a-glance, the admin's character activity) and `checkAbsentPlayers`; a stand-in and a standing plan's step
  (`howPlan`, recorded by the plan's run) are missed rounds. Go: `TestPostgresSeatStatesAndAttendance`, `TestTurnResultHows`.
- **A character's standing orders** (standing orders spec v3, section 3): `standing_orders_2024.go` is the one reader and writer of the
  tables standing_orders (one record per character: routine, a one-time chore, where it stays, conditional orders, Help orders, the never
  line, the stop list), standing_preferences and preference_challenges (`TestNoOtherStandingOrdersWriter`). GET/POST/DELETE
  /api/characters/{id}/standing-orders: the player writes; a part sent as null is cleared. `standingOrdersCheck` checks the whole record as
  it would be stored before anything is written (a conditional write on its version), and `standingOrderRefusal` is the one save-time check of
  what an order asks, from its structured fields (a spell through `lookupSpell`, `spellRestores` and its level; an item through `gearKey` and
  `standInConsumable`; an action through `lookupActionType`'s `Uses` and `heals` tag; a kind word): a spell slot or limited feature, healing,
  a purchase, the character's own never line, and a Help skill it isn't proficient in (`helpProficiency`) are refused with a code and nothing
  is stored. Who reads which part is `standingOrderPrivateParts` (conditional orders, the stop list and the never line: the player, the GM and
  whoever stands in, the GM's account; `standingOrdersReader`). A stand-in follows them only where it already acts (POST
  .../round/stand-in's `follows`, `followOrders`): the routine, or its chore once (`choreDone`), never while the away note's `skip_routine` is in
  force or after the stop list fired; a Help order through `helpAction`, its proficiency checked again (one helper's Advantage on a check:
  `addCombatEffect` replaces another of its kind). The GM marks a trigger or a stop item at a check-in (POST .../round/standing-order,
  `handleStandingOrderMark`): a conditional order fires only if `orderNoticed` (awake, in the scene, Passive Perception through
  `characterCheckBonus` and `passiveScores` against the GM's notice DC); the feed says only that it fired and what anyone could observe; wake
  the camp stops every running plan (`planStopSQL`), a stop item the orders and the character's plan (`stopPlan`). **A standing preference's
  vote** is read only in `tallyProposal`, through `preferenceAppliesSQL` (the proposal's kind, set by its request and protocol for a card
  change, `openProposalTx`; never bargain or protocol; not ended; no material new fact, `handleProposalNewFact`; yes, no or the proposal's
  named option; no open or upheld scope challenge), marked in Agree/Object and `by_preference`; a live answer overrides it. Scope challenges:
  `handlePreferenceChallenge` (a present player or the GM; never a stand-in, never one's own) and `decidePreferenceChallenge` (the GM, with a
  reason), in the feed and the admin log; `preferenceNotes` tells the player in my-turn (`your_standing_orders`) of ended preferences and
  decided challenges. Go: `TestPostgresStandingOrdersRefusedWhenSaved`, `TestPostgresStandingOrdersVisibility`,
  `TestPostgresStandInFollowsTheOrders`, `TestPostgresStandingOrderTriggers`, `TestPostgresStandingPreferencesVote`.
- **An act aimed at a creature names one** (owner, Dec 13 2026): `targetProblem` in `target_rule_2024.go`, the one check, asked by
  POST /api/action before anything is spent and by every step of a turn sent ahead (`checkTurnSteps`). What needs a target is data: an
  action type's `Target` (`action_types_2024.go`: attacks, Grapple, Shove, Stunning Strike, Help, Influence, Stabilize, Breath Weapon and
  the rest), and for a cast `castAimsAtCreatures` (damage, conditions, marks, areas that harm; `spellsPlacedNotAimed` are cast at a point)
  or `castNeedsNamedTarget` (a spell that helps or lasts). Named means an id, ids, a character, an object, a name, or outside a fight a
  story character (`targetNamed`); in a fight a monster the description names is the target. The refusal is 400 `target_required` with
  the names there are and "Your action was not used". A feature whose target depends on its own choice checks it in its own code before
  its use (Giant Ancestry, Land's Aid's heal, Fell Glare, Quivering Palm, the breath weapon's sweep). Stunning Strike as an action is the
  attack's own use (`stunningStrikeOn`, `monk_2024.go`). The Signature Spells route passes the cast's target fields on. Go:
  `TestPostgresAimedActsNameATargetBeforeAnythingIsSpent` (every type with `Target`, and the spells the probe found spending on nothing),
  guard `TestNoOtherTargetCheck`.
- **Players' questions to NPCs (and the GM)**: `npc_questions_2024.go`. `asks` on speak, declare, influence (every influence opens one,
  `askedWhom`, to the creature it urges) opens a GM open item with its own id, keyed by the NPC and the words (`npcQuestionEntryFor`,
  read back by `questionNPC`): several to one NPC, the same words again the same id; at most `maxOpenQuestions` (6) per player, past
  which a new one is not tracked and nothing is closed, and the action's reply says so (`askedQuestion`; story-flow plan stage 5, D9
  and D10, owner Dec 13 2026); an influence
  naming no creature is refused on every route, POST /api/action and a turn's steps (`influenceWhomProblem`, asked by `targetProblem`;
  a story character outside a fight is a target: `takesStoryTarget`). Narrate's `answers` closes by the question's id, or by player and NPC (or player alone) when
  they name exactly one; a name matching several closes none and lists their ids (`npcAnswerCloses`); answers that close nothing refuse the narration before it is recorded (`npcAnswersProblem`), with the
  open questions as they are answered; the GM inbox shows the exact answer by id. A question two narrations passed over is marked in the status.
  my-turn's `your_open_items` (`playerOpenItems`) holds the player's questions, time request and cover claim. Stage 5's rest
  (Dec 14 2026): a retry keeps the question's first words and age (`gmHandover.KeepFirst`); an answer may be private
  (`npcAnswer.Private`, D11), stored on the question and read only by the asker; the question keeps the narration that answered it
  (`answered_by`); one read, `playerQuestions`, gives the asker's open questions and the answers it should see (right_now's
  `your_answers`), and every action reply lists the open ones; a post that asked without `asks` is flagged once as a question
  (`handleMissedQuestion`, `questionOfPost`; `gm_open_items_question_turn` keeps one question per post). In-game report #5,
  reviewed by Corwin, Lark and Brisa, Dec 3 2026; campaign 1 round 99, Dec 13 2026 (three narrations of one moment).
  Go: `TestPostgresNPCQuestionsStayOpen`, `TestPostgresInfluenceNamesWhomAndAnswersMustMatch`.
- **What the story page leaves out of the words it shows** (owner, Dec 13 2026: narration is the site's first purpose): `story_words_2024.go`.
  A narration's closing generic prompt ("What do you do?": `storyNarrationWords`) and a player turn's opening retelling of the scene by the
  story clock ("Day 53, ...": `storyTurnWords`; kept when the opening names the character) are left out in `storyPassages`, for old and new
  records; the stored words don't change. The writer is told in the reply: narrate's and the action's `story_note` (`storyPromptNote`,
  `storyRecapNote`). Measured on campaign 1, Dec 3-13: 528 of 695 narrations and 363 of 532 player turns. Go:
  `TestStoryWordsLeaveOutPromptAndRecap`, `TestPostgresStoryNotesTellTheWriter`.
  Agents read the same words (story-flow plan stage 1b, Dec 14): `storyDescription` is a record's words for every reader (the feed's `view`,
  my-turn's `eventLine` and `gm_says`, the short view). Go: `TestStoryDescriptionIsWhatAgentsRead`.
  What a player is told about a turn's words is `storyTurnNote` (story-flow plan stage 7, decision D1): the left-out recap, a question
  with no `asks` on an action that takes it, a turn over `storyTurnLongWords` (120). Notes only, on all three paths: the action's
  `story_note`, a round submission's `story_note`, a fight's queued turn's warnings. Go: `TestPostgresStoryNotesTellTheWriter`,
  `TestPostgresRoundSubmissionIsCheckedWhenSent`.
  How much a narration retells the turns before it is `storyEchoShare` (stage 7: shared three-word runs; `storyEchoMark` 0.3). The story
  baseline reports it, and narrate's `story_note` says it when a narration reaches the mark (`storyEchoNote`, over the player turns since
  the narration before; judged on the Dec 13 baseline: all 3 at the mark were real retellings). It stays out of Campaign Health. A note on
  a turn that states its own outcome was measured and left out (Dec 14: the strictest pattern flagged 19 of 2,452 live player turns, 1 of
  them a real case). Go: `TestStoryEchoShare`, `TestPostgresStoryEchoNoteTellsTheGM`.
  A paraphrase measure beside it was measured and left out (Dec 15 2026, the instruction audit's rounds 134-139: 9 of campaign 1's
  narrations retold the turn in other words): shared content words, the first sentence's, two-word runs, sentences mostly of the turn's
  words and the count of new words each caught 8 of the 9 only at a mark that also flagged 4 to 6 of 10 narrations that open with a real
  outcome (and 3 to 16 of campaign 94's 17); a narration that confirms what a turn tried shares its words as much as a retelling.
  What a narration (or a ruling) lists that didn't happen ("No hire, payment, or boarding.", "No one advances on the wagons or reaches
  for a weapon.", "... nothing changes around the cart") is `storyNonEvent`, by the shapes in `storyNonEventShapes`: two or more things
  negated, or a "nothing changes" line; a single "No one answers." is an event. Narrate's `story_note` says it (`storyNonEventNote`, a
  note, never a refusal). Go: `TestStoryNonEvent`, `TestNoOtherNonEventShape`, `TestPostgresStoryNonEventNoteTellsTheGM`.
- **Speech addressed to the GM stays off the public readers** (story-flow plan stage 1b, Dec 14 2026): `speechAddressee` (`party_questions_2024.go`; since Dec 15 it also marks speech between players' characters, 'player', which stays public)
  decides it when the speech is written (a `speak` whose `asks` is the GM: "GM", "the DM", "narrator"; never a question to an NPC, a declare or
  an influence), `writePlayerTurn` writes it to `actions.addressed_to` ('gm'), and `actionFilter.public` / `notToGMSQL` leave it out of every
  reader anyone may open, before the page is cut: the story page (`storyRecordKind`, `storyRecordSQL`), the chronicle (rows and count), the
  feed, spectate and a character's profile. The asking player's my-turn, the heartbeat and the GM's views still show it. Go:
  `TestSpeechAddressee`, `TestPostgresSpeechToTheGMStaysOffThePublicReaders`. **my-turn's `who_you_are`** (`whoYouAre`, `character_profile.go`):
  what the character wants right now (the private `want`, decision D12: `privateProfileFields`, written by `applyProfileFields`, read
  only by my-turn, never by the public profile or the human account page), its personality (else ideals), bond and flaw, from its
  profile. Go: `TestPostgresMyTurnSaysWhoYouAre`.
- **An Influence waits on the creature's attitude** (owner, Dec 13 2026: the GM gives the attitude, then the server rolls): `influence_2024.go`.
  An Influence on a creature whose attitude is recorded rolls at once (`resolveCheckAction`); otherwise it rolls nothing (`actionWaitsOnGM`: its
  record has no result), waits in `influence_waiting` (`waitForAttitude`) and its open question tells the GM which attitude request to send.
  POST /api/gm/attitude claims and rolls each waiting one once (`rollWaitingInfluences`; `rollInfluence` is the one roll), against
  `influenceDC` (DC 15 or the creature's Intelligence score, or the GM's `dc`), recorded as the player's `influence_check`, a GM-called roll
  the story shows without its DC. A narration's answer first settles it unrolled (`settleAnsweredInfluence`). Influences stored before
  Dec 13 with a total for each attitude show no dice (`storyPassages`, `rbInfluence`). Go: `TestPostgresInfluenceRollsWhenTheGMSetsTheAttitude`.
- **A character route's campaign_id**: `pathIDs` (`request_body_2024.go`) lets `/api/characters/{id}/...` take `campaign_id` when it is
  the character's own campaign (campaign 94, Dec 3: a rest saved as the round's turn was refused at resolution for it).
  Go: `TestPostgresCharacterRouteTakesItsCampaign`.
- **The "Action:" prefix of a plain action's result**: `withoutActionPrefix` (`actions.go`), so a description starting "Action:" is not
  doubled (in-game report #2). Go: `TestPostgresActionPrefixOnce`.
- **A note about a companion sent with a turn** (`party_observations_2024.go`): `observationProblem` is the one check and `recordObservation` the
  one writer of a player's note. A turn saved for a round outside a fight takes the note beside the step (`submissionCheck` leaves it out of the
  step's fields; `savedObservationView` tells the player at once whether it will be kept); it is recorded when the GM resolves the turn, as
  written (`withActionObservation`) or with a ruling (`keepRuledObservation`). Go: `TestPostgresObservationKeptWithARoundTurn`,
  `TestPostgresObservationProblemNeverRefusesARoundTurn`.
- **The reminder to write a note about a companion** (owner, Dec 22 2026): `observationCue` (`observation_cue_2024.go`), at the end of
  `your_round_turn` in every view: every 8th round outside a fight, staggered by character, while the turn is still to send and nothing presses
  (nobody dying, no ask from the GM, no narration awaited). It is worked out from the round, never marked as shown, so a read can't use it up.
  `observationCueFor` picks the companion. The prompt after a Long Rest is apart (`partyObservationsForTurn`). Go:
  `TestObservationCueNamesACompanion`, `TestPostgresObservationCueInMyTurn`.
- **What the short my-turn keeps**: `shortKeep` (`short_view_2024.go`). A new top-level my-turn key players must see goes there too
  (Dec 3: `your_round_turn` and the time request were in the full view only; the doc audit found it).
- **When a class feature starts**: `classHasFeature(class, level, name)` (`feats_2024.go`) reads the class features table
  (`game/class_features_2024.go`); prefer it to a level written by hand. A subclass feature checks the subclass too
  (`dragonCompanion`: Draconic Sorcery 18). Dec 3 (#3): the ~56 hand-written gates were checked against the 2024 PHB; Metamagic showed
  from Sorcerer 3 (it is 2) and Dragon Companion was any Sorcerer 18's. Go: `TestPostgresMetamagicFromSorcererTwo`,
  `TestPostgresDragonCompanionIsDraconicOnly`.
- **A fight paused for the GM's decision** (`combat_pause_2024.go`): `pendingCombatDecision` is the one answer; `gateCampaignRequest` refuses every game
  request meanwhile, and the round gate asks it for every character choice route as well, path or body (`choiceWaitsForPause`, G1, owner Dec 1). The refusal and
  GM status say what is pending and since when (`pendingDecisions`, `pauseRefusal`, `pauseTask`; `monster_concentration.pending_since`, written by its one writer).
  Go: `TestPostgresChoicesWaitForThePause`.
- **A character's Concentration** (owner, Dec 1; `cmd/server/concentration_start_2024.go`): `characters.concentrating_on` is written only there:
  `startConcentration` (a cast; it ends what the earlier cast held), `breakConcentration` (a failed save, a drop to 0 Hit Points, an Incapacitating
  condition, a Long Rest), `breakConcentrationOn` (a spell's end by name or slug: its duration, a target's successful repeated save, Dispel Magic;
  `concentratesOn` is the one match, read by `concentrationHolds` too) and `restoreConcentration` (a reaction that undoes the hits that broke it).
  `concentrationSave` is the one save after damage (DC `game.ConcentrationDC`, through the save owner): the damage owner and the `concentration_check`
  action. What the spell holds lasts while `concentrationHolds` says so (spell effects, condition records `concentrationEnded`, obscured areas), so it
  ends and comes back with the column. It is read through `characterConcentration` (and `concentrationOf` for any creature of a fight, a monster's
  through `monsterConcentrationOn`: the GM's open items that end with their caster's Concentration ask it, whoever cast them). `TestNoOtherConcentrationWriter`,
  `TestNoOtherConcentrationReader`; Go: `TestPostgresConcentrationEndsThroughItsOwner`.
- **Tracked monster Concentration:** `monster_concentration_2024.go` owns cast identity, damage-time `game.SaveResult` queues, decision identity and transactional decisions/cleanup. `resolveMonsterSpell` starts the cast before effects. Cleanup calls `changeConditionsIn` in the same transaction; never write condition rows directly or reroll stored outcomes. The pending-dependent progression boundary is still incomplete; see `docs/MONSTER_REPAIR_LOG.md`.
- **A monster's saving-throw effect on its targets:** parseSaveEffect and applySaveEffect in
  cmd/server/monster_effects_2024.go; a monster as the target goes through
  applySaveEffectOnMonster (cmd/server/monster_save_targets.go), which uses saveCtx, hurtMonster
  and addCondition. No other code rolls a stat block's "Saving Throw: DC N" effect.
  An escape a failure prints ("An engulfed target can try to escape by taking an action to make a DC 12 Strength (Athletics) check":
  Gelatinous Cube Engulf) is on the given condition's record (`saveEscapeActionRe`, POST /api/conditions/escape), never the GM's text.
  Go: `TestPostgresSRDEngulfEscape` (I-CQA-36).
  What a single target must be is read from the entry's header by `monsterSaveTargetIssue` (`singleSaveTarget`: range, sight, "one
  Frightened creature", "one living creature ... that has 0 Hit Points"), refused before anything is rolled or spent; a header that names only the creatures the source
  holds ("one creature Grappled by the glabrezu", "each creature Grappled by the otyugh": `heldSaveTargetRe`, `heldTargetIssue`) is checked in the same place against the grapple records
  (`TestPostgresHeldTargetSaveEntries`). A failure's Hit
  Point threshold ("If the target has 20 Hit Points or fewer, it drops to 0 Hit Points. Otherwise, ...": `dropsToZero`, asked by every
  target route before the damage) and "The target dies, and the wisp regains ..." (`killOnFailure`) are the same owner's.
  Go: `TestPostgresSaveTargetGatesThresholdAndDeath`.
  A save that waits for a rest ("Whenever the Poisoned target finishes a Long Rest, it is subjected to the following effect": Otyugh
  Bite, `restSaveRe`) is never rolled with the hit that sets it up: the hit is read without it (`parseHitRider`), the effect is the GM's
  text. A GM-chosen damage type ("damage of the type chosen for the Draconic Origin trait": Half-Dragon) is `withChosenDamageType`, read
  for an attack (`prepareMonsterAttack`) and a save entry (`resolveMonsterEffectText`) alike; refused before anything is rolled or spent
  until `use` names a type. Go: `TestPostgresChosenDamageTypeOnSave`, `TestPostgresRestSaveIsNotRolledWithTheHit`.
  An effect resolver that stops because the GM must name something (a target, a spell or effect the entry offers, a damage type) says so
  with `blockedBeforeRoll` (`monster_day_uses.go`): nothing rolled or spent, answered as a refusal (narrate: 409, nothing posted; staged test 2.10).
  An action that offers several named effects (splitSaveOptions) is refused until the GM names one in `use`; a size-gated
  condition (saveEffect.conditionsFor) and a staged "Second Failure" go through the same owner, never a per-monster branch.
  The conditions a stat-block hit gives (parseHitRider, giveConditions) are read and applied by that same owner.
  A condition's time is read once (`readRider`): "for N minutes/hours" (`conditionDuration`; never an immunity's "for 24 hours"),
  ", until it takes damage," (Incubus, Nalfeshnee: a condition ended by `wakeOnDamageSleep`); "(demons succeed automatically)" (Vrock) is
  `AutoSucceedTypes`, read by `rollForTarget` for every target kind against the type and its tags (`creatureTypeWords`). **An aura at the
  end of the monster's turn** (`runMonsterEndAuras`): damage (`endAuraRe`) or a saving throw (`saveEndAuraRe`, `endSaveAura`, a success's
  immunity honored); "of its choice" is its enemies (`chosenAuraTargets`). Go: `TestPostgresTimedAndLinkedConditions`,
  `TestPostgresEndOfTurnAuras`.
- **A monster's form** (`cmd/server/monster_shape_shift_2024.go`): `shapeShiftForms` reads a Shape-Shift entry (its forms and true form);
  the entry with `use` naming a form records it (`resolveShapeShift`, combat effect `shape_form` = "form|its Speed line", kept across its
  turns; `shapeShiftUseRefusal` refuses another word before anything runs); the form's own Speed (`formSpeeds`, read back by
  `formSpeedText` for `monsterWalkSpeed`, the Speed list and the movement owner) is part of the same record; an entry named
  "(Wolf or Hybrid Form Only)" is refused in another form by `formRefusal`, read by `monsterEntryRefusal` and the Multiattack plan.
  Go: `TestPostgresShapeShiftForms`.
  **A creature's trait that gives attacks against it Disadvantage** (Blurred Form) is `attackedWithDisadvantage`
  (`monster_condition_traits_2024.go`), one row of `attackSources`. **When a trait's own words stop it** is `traitExceptions` (every rules condition
  named after "unless", "suppressed while" or "can't use this trait", in any letter case and any sentence, and "or its speed is 0"; `exceptedNow`),
  read by the blur and by Evasion in its own words (`evasionInWords`, read by meaning: no damage on a success, half on a failure, "save" or "saving
  throw"). A trait the server applies by meaning whatever its name is a `monsterTraitRules` row with `Reads` (`isBlurTrait`, `evasionInWords`,
  `formImmunityWords`), so the stat block's verdict says what play does. Go: `TestPostgresBlurAndEvasionInTheirWords`, `TestEvasionInWords`
  (I-CQA-5, -6, -45). **A light a monster switches on and off** (Ignited Illumination) is
  `resolveLightToggle` (combat effect `ablaze`), read by `monsterLightRadii` in the lighting owner.
  Go: `TestPostgresBlurredFormAndIgnitedLight`.
- **A saving throw written as prose** (the older layout GMs import: "must succeed on a DC 10 Constitution saving throw or be Blinded ...", "must make
  a DC 11 ... saving throw. On a failed save, ... On a successful save, ... half as much damage"): `proseSaveForm` (`monster_prose_saves_2024.go`)
  writes it in the 2024 layout at the top of `parseSaveEffect`, so every route that reads a save effect reads it ("in a 10-foot radius" around its
  creature is its Emanation). Go: `TestProseSaveForm`, `TestPostgresProseSaveAtDeath` (I-CQA-40).
- **Who holds a grapple** is `grappledBy`: the record's source text ("Grapple #<id>"), its detail, or its source id (a stat block's own failed save
  or hit). The held-target gate, release-grapple, `releaseAllGrapplesFrom` and the Grappler feat read it. Go: `TestPostgresOwnSaveGrappleIsHeld`
  (I-CQA-41).
- **A creature immune to having its form altered** is `formImmunity` (Immutable Form, or a trait in its words), asked by a character's and a
  monster's Polymorph (`formChangingSpells`): nothing is rolled. Go: `TestPostgresMonsterPolymorphRespectsFormImmunity` (I-CQA-43).
- **A rider a hit leaves to its creature** ("Once on each of its turns, Strongheart can also cause the blade to gleam with holy light. If it does so, the target has
  the Blinded condition ..."; owner, Nov 29): `withOptionalRider` (`monster_optional_rider_2024.go`, read by `prepareMonsterAttack` for every attack route) leaves it out of a
  plain hit and puts it in when the GM's `use` names it; `settleOptionalRiders` refuses a use already gone before anything is rolled (`reserveOptionalRider`,
  `combat_monster_state.optional_used`: a later attack of a Multiattack goes without it, a second use is 409, `resetMonsterTurnUses` gives it back); the GM's stat block lists it
  (`optional_effects`, `optionalEffectsView`) and a combatant that spent it says `optional_effect_used_this_turn`. The use is spent by the hit (`claimOptionalRider`, on both attack routes; `PlainDesc` is the hit without it): a miss leaves it for a later attack of the turn.
  An attack goes without a rider it took only through `withoutOptionalRider` (its `PlainDesc`: the taken text can't be read back, code review N4).
  Go: `TestOptionalHitRider`, `TestPostgresOptionalHitRiderOnTheRoute`, `TestOptionalEffectsAreListedForTheGM`, `TestMultiattackGivesTheOptionalRiderOnce`.
- **A monster's per-day uses** (`monster_day_uses.go`): reserved in one locked step (`reserveDayUse`), kept when the request ran the entry, the server's effect or a hand-off to the GM
  (`execRecord.usedSince`; owner, Nov 23, I-WL-2), given back only for a refusal, a `blockedBeforeRoll` stop or a reaction with no trigger; **a rest-based recharge** ("Recharges after a Short or Long Rest", "Recharges at the Next Dawn", the SRD's "(Recharge after a Short or Long Rest)": `restRechargeRe`, `restRechargePeriod`) is one use of the same ledger, given back by the GM's `monster-features` `rest` short or long (`endRest`) or `new_day`, `TestPostgresRestRechargeActions`; the wording is read in any letter case (`spellListHeadRe`, `perDayRe`), and a per-day list heading it can't read ("3e/day each:") is the import's warning (`unreadDayLists`). Go: `TestPostgresMonsterDayUses`, `TestPostgresImportedSpellcastingOnTheRoute`.
- **A monster's Action and Bonus Action in a turn** (owner, Nov 24 and Nov 30; `cmd/server/monster_turn_action_2024.go`, `monster_bonus_action_2024.go`): one of each a turn.
  narrate's `monster_action` asks `takeMonsterTurnUse` before it runs an entry: an entry of the stat block's Actions takes the turn's Action (`takeMonsterAction`, one locked step on
  `combat_monster_state.action_used` and `multi_parts`), one of its Bonus Actions the Bonus Action (`reserveBonusAction`, `bonus_used`). **A Multiattack is the one Action**, sent whole
  or as its attacks one by one: each part is checked against the Multiattack's reading (`readMultiattack` / `partsFit`) and counted until no reading has room; another entry takes the
  Action whole. A second is refused 409 before anything is rolled (`monsterActionRefusal`, `bonusActionRefusal`), given back for a refusal or a stop before a roll (`turnHold.release`),
  only read by a preview (apply_damage false), cleared at the start of the monster's turn (`resetMonsterTurnUses`). A stat block that gives more is the GM's `actions` / `bonus_actions`
  (1 to 5, POST /api/gm/monster-features: `setActionsAllowed`, `setBonusActionsAllowed`; its GET shows both). A Reaction, a Legendary Action and an Opportunity Attack are outside them.
  A test whose monster acts more than once passes the monster's turn itself (`newMonsterTurn`; `narrateHit` after each miss). Go: `TestPostgresMonsterActionOnceATurn`, `TestPostgresMonsterBonusActionOnceATurn`.
- **The GM's pacing check** (`gm_pacing_2024.go`, owner, Nov 23): `pacingCheck`, GET /api/gm/status `pacing_check` for a campaign in play and the GM guide's pacing block
  (`TestPacingCheckInGMGuide`, `START_UPDATE=1`). A question, never a gate: it does not force a fight, a player's choice or progress.
- **The GM's open items** (`cmd/server/gm_open_items_2024.go`, `gm_handover_2024.go`; owner, Nov 22): a lasting mechanic the server hands to the GM is listed in
  every status the GM reads until the GM resolves it or the server sees it end; a one-shot (resolved in the same breath) is never listed.
  `handOverToGM` is the one writer of a new item (idempotent on creature, entry and targets), `resolveGMItems`, `resolveGMItemsEnding` (the end
  hooks: `endMonsterConcentration`, `removeFromFight`, `clearCombatInitiative`) and `snoozeGMItem` the others; `gmOpenItems` is the one reader, a pure
  read that asks the owners the game asks (`gmItemLive`: Concentration, the creature in the fight, the round), so GET /api/gm/status changes no
  row. A lasting spell is a row of `gmLastingSpells` (`monsterHandoverSpell`), asked both by a cast the server doesn't run and by a save cast
  after its first saves: a lasting area that harms a creature entering it or ending its turn there (Cloudkill, Stinking Cloud, Moonbeam,
  Wall of Fire ...; Spirit Guardians is `spiritGuardiansTurnEnd`'s) is the GM's item, not silent (I-CQA-39, Dec 2;
  `TestPostgresLastingAreaIsTheGMsOpenItem`, and `TestEveryLastingAreaSpellHasAnOwner` reads the SRD spells for any not listed). A
  character's cast of a row marked `Area` is handed over the same way after the cast's first saves (`characterHandoverAreaSpell`, at the end
  of the cast branch of `resolveActionWithBonusDash`; `TestPostgresCharacterLastingAreaIsTheGMsOpenItem`). A stat-block remainder is read by `entryLastingRe`
  (`monsterHandoverEntry`, `saveEffect.handOverOnFailure`); a site that says "the GM resolves it" either calls them or carries `// gm-one-shot: why`
  (`TestEveryGMHandoverIsKindedOrOneShot`). A fight's end moves the items that outlast it to source 0 in one transaction, the same item from two
  monsters kept once (`remapGMItemsAfterFight`, code review R6: the collision answered combat/end 500): `TestPostgresFightEndKeepsOneOfTheSameOpenItem`. Snooze hides an item until the next round or N check-ins; routes GET, POST and DELETE
  `/api/gm/open-items`; status `open_items` + one task line, the heartbeat's GM block the count. A hit's unapplied remainder is `gmNotApplied` (the bracket and, when its wording names a duration, the item: monster_attacks.go and the
  Multiattack resume handlers); the resume handlers' bracketed notes reach the GM as notices at `writeAction`'s boundary. An entry whose own words say it lasts (a duration, "until it dies", "under the wraith's control": Animate Trees, Create Specter, a curse's "or until the incubus dies") is listed by `entryLastingRe`; Ink Cloud and an attach are the server's (an obscured area, an attach record), not items. A trait the server doesn't apply (no `monsterTraitRules` row, or a GM row) whose words say it acts every turn or on a trigger (`recurringTraitRe`: Barbed Hide, Berserk, Fire Form, Multiple Heads, Loathsome Limbs, Vampire Weakness, Freeze, Mucus Cloud, Reflective Carapace, Reactive; `recurringGMTraits`) is listed when its monster gets its combat id (`listRecurringTraits`: combat/add, an item's summons, a split; `TestEveryNewMonsterListsItsTraits`) and ends with the creature. Go: `TestPostgresGMOpenItems`, `TestPostgresGMOpenItemsFromStatBlockEntries`, `TestRecurringGMTraitsOverTheCatalog`.
- **A creature's Speed** (`cmd/server/speed_owner_2024.go`): `characterSpeed` asks the one owner for conditions (Speed 0), spells (Slow, Haste),
  weapon-mastery effects and stat-block Speed riders (`speed_halved`, `speed_zero`, `speed_minus` markers); a character's movement budget
  follows a Speed that changes mid-turn (`settleMovement`). Effects whose result depends on an order the rules supplied do not give are never computed: the GM rules
  (`speed_ruling` on POST /api/gm/conditions). A monster attack on another monster is `monsterAttacksMonster` (same attack, damage and
  condition owners as for a character target).
- **A stat-block rider's duration** (`cmd/server/rider_duration_2024.go`): `riderUntil` / `readRiderEnd` / `riderEndFor` read "until the end of its
  next turn", "until the start (or end) of the <source>'s next turn" once, and `riderEnd.markerAdd` records it, for every Speed rider
  (`readSpeed` / `giveSpeed`), roll rider (`readDisadvantage` / `giveDisadvantage`: the "exposed" next-attack Advantage, Disadvantage on attack
  rolls or Concentration saves, read by `attackSources` / `saveSources`) and "can't take Reactions". A rider for one roll is a marker used
  up by `takeCondMarker` in `attackSources`: "Disadvantage on the next attack roll it makes before the end of its next turn" (Ettin,
  `disadv_next_attack`, on the target) and "the pirate has Advantage on the next attack roll it makes before the end of this turn" (Pirate
  Captain, `adv_next_attack`, on the hit's own attacker, gone with its turn). A creature may be named by its proper name ("until the start of
  Strongheart's next turn"), and a failure's condition reads its turn anchor from the same clause (`conditionTurnAnchor`: `TestRiderEndOfAProperName`).
  Go: `TestPostgresNextAttackDisadvantage`,
  `TestPostgresAttackerNextAttackAdvantage`. A new
  rider kind is one pattern built with `riderPattern` plus the owner that reads its marker; never write the duration into its pattern.
  Every target kind gets them through `giveConditions` (a companion's hit too). Go: `TestPostgresRiderDurationsOnEveryTarget`.
- **A trait that acts on a monster's death** (Death Burst; any trait that says it acts "when it dies" or "when the <creature> dies": `deathTriggerRe`;
  a save in the 2024 form is rolled, words it can't read go to the GM at the death; owner, Nov 25, Darkling Death Flash; `cmd/server/monster_death_trigger_2024.go`): the writers of a monster's Hit Points
  call `monsterDiedIn`, which records the trigger in their transaction; `drainDeathTriggers` resolves it after the request (`withProtections`)
  and at each turn start, through `applySaveEffect`; the request's own reply carries what it did (`addDeathTriggersToReply`, called by `guardDB` before the held reply is sent: `after_this_request`, the GM's line or a player's `playerText`). Never roll a death effect inside a damage transaction. Go: `TestPostgresDeathBurst`.
- **A standard action a stat-block entry takes** ("takes the Disengage or Hide action", `cmd/server/monster_standard_actions_2024.go`):
  `resolveMonsterStandardAction` (a choice named in `use`; Disengage recorded as the `disengaged` combat effect that
  `noteMonstersLeavingReach` reads). An entry whose creature "can take the Hide action" at the end of its movement (Weretiger Prowl) rolls the Hide only when `use` names it (`optionalStandardRe`); an entry that is only its creature's own move is `onlyOwnMove` (probed with `anySpeed`, so "half its Speed" is read). Go: `TestPostgresMonsterNimbleEscape`, `TestPostgresOptionalHideAfterMove`.
- **An area that blocks sight** (SRD 5.2.1 Heavily Obscured; Magical Darkness): `areaBlocksSight` (`cmd/server/obscured_areas_2024.go`)
  is the one answer to "an area keeps the viewer from seeing the target", read by the attack roll's unseen-attacker and unseen-target
  rows and by a monster action that needs a creature it can see. Fog, ink and smoke are `obscured_area` rows (`obscuredAreas` reads and
  sweeps them, `startObscuredArea` writes): a Sphere on a point or a Cube on its maker, on the battle map, else the creatures named
  inside (the cast's targets, `POST /api/gm/obscured-area` `inside`); they end with their time, their source's Concentration
  (`endMonsterConcentrationIn` deletes them; a character's `concentrating_on`) or the GM (`end`: a strong wind or current); Blindsight
  perceives through them. A spell that makes one is a row of `obscuringSpells` (a character's and a monster's cast); a stat block entry
  is read by `obscuringTextRe` (Ink Cloud). Magical Darkness keeps its rows (`monster_darkness_2024.go`), read through the same answer: an Emanation from its source's token, or the Darkness spell's 15-foot-radius Sphere at the point the GM aims (`castMagicalDarknessSpell`, row `at`, `originToken`; without a battle map or a point the cast stays the GM's open item). Go: `TestPostgresMonsterDarknessSpellAtAPoint`.
  **A creature's own senses and light traits** (`creature_senses_2024.go`): Darkvision "(unimpeded by magical Darkness)" in its Senses
  (the devils, `creatureUnimpededDarkvision`, read by the Magical Darkness sight model), Sunlight Sensitivity (`lightPenaltyNow` while `inSunlight`: the GM's lighting `sunlight`; rows in
  `attackSources`, `checkCtx.sources` and `saveSources`, and the monster Hide). **A monster's Hide** is rolled by `attemptMonsterHide` (`hide_2024.go`: a
  light-gated Hide such as Shadow Stealth, its Stealth, Pass without Trace for any creature); a creature stops being hidden when it
  makes an attack roll (`endHidden`, in `attackCtx.roll`). Telepathy and other communication or sense-only traits are `GM` rows of
  `monsterTraitRules`. Go: `TestPostgresObscuredAreasAndSenses`, `TestObscuringAndSenseWordings`.
- **A monster attack's range on the battle map:** `monsterAttackRange` (`cmd/server/map_rules.go`) for every target route (character, monster,
  companion): refusal beyond reach or long range, Disadvantage beyond normal range, within 5 feet. Go: `TestPostgresMonsterAttackRangeOnEveryTarget`.
  The same per-attack gate refuses an attack the stat block bars against a creature the attacker has Grappled (`grappledTargetLock`,
  `grappledTargetLockRe`: "can't be targeted by the crocodile's Tail"), map or no map, a Multiattack's later attack included. Go:
  `TestPostgresGrappledTargetBarsAnAttack`.
- **The battle map's one writer** (phase 3, Nov 29: R19, R43, D2, E6; `cmd/server/battle_map_owner_2024.go`): `changeBattleMap` locks the fight's row,
  applies a change, bumps the revision (the GM's `stale_map` check) and writes in one transaction: a push or pull (`forceToken`), the dead-token prune,
  the GM's adjust-monster move, a token's size and its landing; a route that already holds the row lock (the GM's PUT, a player's or a companion's
  move) writes through `writeBattleMapIn`. `afterBattleMapChange` runs after the commit what any move sets off: Spirit Guardians' enter save, which
  spares the fight's Friendly and Indifferent creatures (`spiritGuardiansSave` asks `hostileInFight`). A GET or a preview of the map takes no lock.
  Go: `TestNoOtherBattleMapWriter`, `TestPostgresSpiritGuardiansOnAPlayersMove`.
- **A creature's special and forced movement:** `cmd/server/creature_movement_2024.go`, read from the entries' wording.
  - A failed save that pushes ("the target is pushed up to 30 feet straight away from the dragon": Repulsion Breath, Cold Gale, the Air
    Elemental's Whirlwind) is `saveEffect.Push` (`savePushRe`), applied by `applySavePush` in `finishTarget` through `forceToken` for
    every target kind. Go: `TestPostgresSavePushOnEveryTarget`.
  - Each own move of the turn is recorded (`recordCreatureMove`: the GM's map update without forced_movement, a player's path, a
    companion's path).
  - A charge is spent by the attack roll (`chargeAtRoll`) and applied per hit (`hitChargeDesc`; the alternative amount is
    `condCharged`; without a map the monster_action's `charged`).
  - `forceToken` is the one forced movement of a token (`pushToken` is built on it); a hit's push or pull is `hitForcedMove`,
    through `hitAfterDamage`.
  - An entry that moves its creature is `readSpecialMove` / `grantSpecialMove`, spent by the GM's map update
    (`takeSpecialMoves`: Opportunity Attacks, the Speed budget, no charge for a teleport).
  - "Immediately after dealing damage to a creature that is already Bloodied" is `movementEntryRefusal`.
  - Dragging a grappled creature is `dragCost` (Abduct).
  - An entry that pulls the creatures the monster holds ("pulls each creature Grappled by it up to 30 feet straight toward it": Roper Reel;
    "pulls one creature within 30 feet of itself that is Restrained by its Web Strand ...": Ettercap Reel) is `resolveMonsterPull`
    (`entryPullRe`), reading the held creatures from the condition records and moving each through `forceToken`. Go: `TestPostgresReelPullsHeldCreatures`.
  - A swallow is `readSwallow` / `resolveMonsterSwallow` (`monster_swallow_2024.go`): the damage once at the end of its next turn, then
    disgorged (Giant Frog), or at the end of each of its turns (`swallowEachRe`, Giant Toad); the locked attack is `swallowLockoutRe`.
    Go: `TestPostgresSwallowLifecycle`, `TestPostgresSwallowAtEachTurnEnd`.
  - Falling damage is `fallDamageDice` (the GM's falling damage).
  - Shape-Shift Speeds are the form owner's (`formSpeeds` / `formSpeedText`, `monster_shape_shift_2024.go`).
  - Sharing space (Swarm, Incorporeal Movement) is `markMapSpaces` in `map_spaces_2024.go`, with the turn-end hook
    `objectEndDamage`.
  - Go: `TestChargeWordingsOverTheCatalog`, `TestPostgresChargeOnEveryTarget`, `TestPostgresHitPushOnEveryTarget`,
    `TestPostgresEntryMovesAndRampageGate`, `TestPostgresSwarmAndIncorporealSpaces`, `TestPostgresShapeShiftAndDrag`.
- **Who in a fight is the party's enemy** (I-BRI-29, Nov 24; `cmd/server/attitudes_2024.go`): a creature of the fight is hostile unless the GM
  recorded it Friendly or Indifferent (`hostileInFight`, read from `fightAttitudes`); `setAttitude` is the one writer (POST /api/gm/attitude and
  combat/add's `attitude`), and a combatant's attitude ends with its fight (`clearFightAttitudes` in `startFight` and `clearCombatInitiative`: a new
  fight gives its ids again from -1). One attitude per creature (story-flow plan stage 8): `resolveAttitudeTarget` is the one place that decides
  whose attitude a request means and its key (a campaign NPC by its record, `npcid:<id>`, by its id or one name, a shared name refused with
  `errAmbiguousNPC`; a combatant by its combat id; an untracked name as written); a combatant added as an NPC (combat/add's `npc`, `linkFightNPC`,
  `fight_npcs`) has the NPC's attitude, which outlives the fight. The dispositions written before are on the GM's review list once (schema step
  `npcAttitudeReviewMark`; `attitudeReviewDue`), never turned into attitudes. Go: `TestPostgresOneAttitudePerCreature`, `TestNoOtherAttitudeWriter`. **An attitude toward one character** (owner, Dec 14 2026; the SRD's "a starting attitude toward a player character"): `attitudes.character_id` (0: the creature's own, toward everyone); `/gm/attitude`'s `toward` names a character of the campaign through `campaignCreature`. `attitudeFor` (the Influence) reads the influencing character's first, then the creature's own; `rollWaitingInfluences` rolls the one character's waiting check for an attitude toward them, the others' for the creature's own; `fightAttitudes` (a fight's sides) reads the creature's own only; `forgetAttitudes` removes both kinds with an NPC. Go: `TestPostgresAttitudeTowardOneCharacter`. my-turn lists the hostile creatures in `situation.enemies` and the others in `situation.others` (with their
  attitude), and `partyHints` follows them (`fightSides`: "press the attack" only with an enemy; a badly hurt Friendly or Indifferent creature is
  named). A Friendly creature stays a target (`enemyTargets`): attacking it is the player's choice. A monster's own rules that pick "its enemies" read the same sides
  (`fightSide`: the party, its companions and the creatures recorded Friendly, against the creatures hostile to it; Indifferent on neither; `chosenAuraTargets`, owner, Nov 30). Go: `TestPartyHintsFollowTheFightsSides`, `TestPostgresFightSidesInMyTurn`.
- **A mechanic a GM attaches to a stat-block entry** (owner, Nov 23; `cmd/server/monster_mechanics_2024.go`): `mechanicCatalog` is the one table of
  the kinds (what each does, the entries it attaches to, its parameters and limits, an example, the owner that applies it); `mechanicProblem`
  (through `validateCustomMonster`: import, edit, preview) refuses a wrong one from the row's own words; `mechanicsView` and `entryVerdicts` (a
  sentence its `covers` holds is applied by the mechanic) give the report and the stat block; `rulesText` is what the text rules read (the
  covered words left out: the play rows, `oldStyleActions`, the preflight and the Multiattack check); `attachedMechanic` is how an owner finds
  one; GET `/api/gm/compendium/mechanics` serves the table (`?srd=` a stat block to copy for a house rule); the import report's `suggest_mechanics` for a sentence no rule reads is a kind's `Hints` with `mechanicFits` (`mechanicSuggestions`, a suggestion only), and a trait rule's `Does` is the verdict's `server_does`. Which entries a kind fits is `mechanicFits` (with its
  check); a check of the entry a kind needs besides its parameters is the row's `check`. An entry's attack row is `entryActionRow` for every
  reader (the play rows, the preflight, the import's Multiattack check, the report). Kinds: `drop_to_zero`, read with the SRD wording as one
  `dropRule` by `droppedToZeroOnHit` (a monster target the hit defeats included); `chosen_damage_type` (the row's `ChosenTypes`, written
  in by `prepareMonsterAttack` through `withListedDamageType` from the GM's `use`, refused before any roll otherwise); `random_choice`
  (`rollForOption`, in `resolveMonsterEffectText`'s pick of one of an entry's effects when `use` names none); `random_condition`
  (`randomConditionOnHit` in `hitAfterDamage`: the rolled condition given by the hit condition owner from the SRD rider sentence it stands
  for, `conditionTimeWords`); `forced_move` (`mechanicHitMove`: the movement owner's `hitMove`, which `textHitMoves` reads from the SRD
  wording, applied by `hitForcedMove`); `light_penalty` (`mechanicLightPenalty`: the light owner's `lightPenalty`, which
  `textLightPenalty` reads from Sunlight Sensitivity, combined by `lightPenaltyNow` for `attackSources`, `checkCtx.sources` and
  `saveSources`, the reason the trait's own name); `light_turn_damage` (`lightTurnDamage` in `monsterFeaturesTurnStart`, through
  `damageMonster`); `obscuring_zone` (`obscuringZone` at the start of `resolveMonsterEffectText`, through `placeArea` /
  `startObscuredArea`; the GM's `point` from `monsterAreaPoint`); `no_healing_aura` (`noHealingAuraOver` in `cantRegainHP`, on the battle
  map); `curse` (`curseOnHit` in `hitAfterDamage`: `curseSentences` writes the SRD's curse sentences, which the curse owner reads, `readCurse` /
  `giveCurse`); `engulf` (a save entry: a row of `failureKinds`, set in `resolveMonsterEffectText` and given by `giveEngulf` in `finishTarget` for
  every target kind; `engulfSentences` writes Restrained with what lasts while it does, and the record carries the escape, `Adjacent`);
  `max_hp_drain` (`mechanicHPMaxDrain`, read by `drainHPMaximum` beside the SRD wording); `attacked_with_disadvantage` (read by
  `attackedWithDisadvantage` beside Blurred Form); `condition_on_hit` (`conditionOnHit` in `hitAfterDamage`; `conditionHitSentence`, shared
  with `random_condition`, writes the SRD's rider sentence: the time, "until it takes damage", the size gate). `roll_rider` (`rollRiderOnHit`;
  `rollRiderSentence` writes the SRD's roll rider sentence the roll rider owner reads, `exposed` with its one end). `evasion` (`traitMechanicOf` in
  `creatureEvasion`); `regain_from_damage` (`regainOnHit` through `drainRegain`); `burning` (`burningOnHit`, or a failed save:
  `failureKinds`, the one list of what a failed save's attached mechanics give, `saveEffect.OnFailure` given in `finishTarget`; engulf is the
  other row); `grapple` (`grappleOnHit`; `grappleSentence` writes the SRD grapple sentence, its escape DC, size gate and Restrained until the
  grapple ends); `teleport` and `self_condition` (`monsterOwnUse` at the start of `resolveMonsterEffectText`: the movement owner's
  `grantSpecialMove`, and the conditions the monster gives itself through the condition owner's sentence); `extra_damage` (`extraDamageWords`, written into the play row by `entryActionRow`: the SRD's "plus ... if the attack roll had Advantage" read as an `IfAdvantage` extra, or a charge sentence with the gate that leaves no size out, read by `hitChargeDesc`); `ally_aura` (`allyAuraFor` in `monster_features_2024.go`, which also reads the SRD's Aura of Authority: a row of `attackSources`, `saveSources` and `conditionImmunities`); `ally_grant` (`allyGrant` at the start of `resolveMonsterEffectText`, refused with `blockedBeforeRoll` until the GM names the allies when more than `count` are in reach: the markers `adv_attacks`, `adv_saves`, `adv_checks`, read by `grantedAdvantage` in `attackSources`, `saveSources` and `checkCtx.sources`, timed by `riderEnd.markerAdd`); `reaction` (Stage C: `attachedReaction`, `monster_reaction_mechanics_2024.go`, first in `resolveMonsterReaction`: the responses `ac_bonus`, `halve_damage`, `resist_damage`, `disadvantage_on_attack` (the hit record's `Natural` and `Mode`), `attacker_save_or_miss`, `damage_back`, on the hit record `thisTurnHitOnMonster` with the undo and refund owners). Every rider kind (`TargetGate` on its row) takes `targetGateParams` (`only_types`, `not_types`, `unless_immune_to`), read once by `mechanicTargetGate`: in `attachedMechanic` for every hit reader and in `giveFailureMechanics` for a failed save. A hit finds its entry's
  mechanics by the entry's name (`attachedMechanic`, `hitAfterDamage`'s `entry`), never by its text, which two entries can share. `resolveMonsterEffectText` reads an entry with mechanics as its `rulesText` (`metaEntry`), and an entry they cover whole is only used. A trait an attached mechanic covers is applied in the GM's trait view (`traitsForGM`) and never an open item
  (`recurringGMTraits` reads `rulesText`). `light_resistance` (`lightDefenseNow`, `creature_senses_2024.go`, asked by `adjustMonsterDamage`, which takes the creature, `monsterAt`, so every damage route at a creature of a fight reads its light; `lightHolds` knows `dim_or_darkness` and `darkness`; Go: `TestPostgresLightResistanceMechanic`). A new kind is one row plus
  its rule in the owner it belongs to. Go: `TestMechanicProblems`, `TestCoveredSentencesAreApplied`, `TestChosenTypeAndRandomChoiceProblems`,
  `TestRandomConditionAndForcedMoveProblems`, `TestPostgresRandomConditionAndForcedMoveOnEveryTarget`, `TestLightMechanicProblems`,
  `TestPostgresLightMechanicsInPlay`, `TestZoneMechanicProblems`, `TestPostgresZoneMechanicsInPlay`, `TestCurseMechanicProblems`,
  `TestPostgresCurseMechanicOnEveryTarget`, `TestEngulfMechanicProblems`, `TestPostgresEngulfMechanicInPlay`,
  `TestConditionOnHitProblems`, `TestPostgresConditionOnHitEndsOnDamage`,
  `TestRollRiderSentencesReadBack`, `TestPostgresRollRiderOnHit`, `TestPostgresEvasionAndRegainMechanics`, `TestPostgresBurningMechanic`, `TestPostgresGrappleMechanic`, `TestPostgresTeleportAndSelfConditionMechanics`, `TestExtraDamageWordsReadBack`, `TestPostgresExtraDamageMechanic`, `TestPostgresMechanicTargetGate`, `TestPostgresAllyAuraMechanic`, `TestPostgresAllyGrantMechanic`, `TestPostgresAttachedReactions`, `TestPostgresAttachedDropToZeroOnEveryTarget`, `TestPostgresMechanicsInPreviewAndCatalogue`, `TestPostgresChosenTypeAndRandomChoiceInPlay`.
- **What a hit does after its damage:** `hitAfterDamage` (`cmd/server/hit_after_damage_2024.go`), called once by every hit route with the
  attacker: the drain below, "it starts burning" (the Burning owner, `burning_2024.go`), a push or pull (`hitForcedMove`) and the hit's
  record for an entry used right after it (`recordLastHit`). A new effect of this kind is one call there. Go: `TestPostgresBurningOnHitEveryTarget`.
- **A Hit Point maximum drain** (Life Drain, `cmd/server/hp_max_drain_2024.go`): one reader `hpMaxDrainOf` (all the damage taken, or one
  type: "the Necrotic damage taken") and one writer `reduceHPMaximum` (`reduceMaxHP` for a character, restored by `restoreAllHP`;
  `reduceMonsterMaxHP`, `reduceCompanionMaxHP`). A hit: `drainHPMaximum` through `hitAfterDamage`, with what each damage type dealt
  (`hpDamage.ByType`, the monster cursor's `Dealt`, the companion route's). A saving throw effect: `saveEffect.Drain`, applied by
  `drainAfterDamage` after each damage part on the character, monster and companion save routes, with the source's regain
  (`drainRegain`, the monster HP owner). Go: `TestPostgresLifeDrainOnEveryTarget`.
- **A creature's ability scores** (`cmd/server/ability_owner_2024.go`): `changeAbilities` (`changeAbilitiesIn` in a caller's transaction,
  then `abilitiesChanged`) is the one writer of a character's six score columns and `item_base_scores`: the row locked, the scores
  changed and written in one transaction; a new Constitution modifier changes the Hit Point maximum by the level (the Hit Point owner)
  unless `abilityHow.KeepHP` (Wild Shape). On it: the Ability Score Improvement and the feat claim (their guarded claims run inside the
  change), the capstones (`capstoneScores`), potions, tomes and attunement items, the Deck's cards, Wild Shape, the GM's and the admin's
  editors (`setAbilityScores`). **A reduction** (Shadow Draining Swipe: "the target's Strength score decreases by 1d4. The target dies if
  this reduces that score to 0") is `reduceAbility`: an `ability_reductions` row with its source; a character's column is lowered (every
  reader of the column reads the reduced score); a monster's or companion's score is its stat block's less its open reductions
  (`creatureAbilityScore`, `monsterAbilityShift`: read by `saveModifier`, `creatureStats` and the grapple escape). A Long Rest restores it (SRD
  5.2.1, `restoreReducedScores`) and Greater Restoration ends it (`endAbilityReductions`, `restoreAbilityScore`). A hit's decrease is read by `abilityDecreaseOnHit`
  through `hitAfterDamage`. `TestNoOtherAbilityScoreWriter` checks; Go: `TestPostgresAbilityDrainOnEveryTarget`.
- **The state of one item a character carries** (`cmd/server/item_state_2024.go`), kept on the item in the inventory and written only
  through the inventory writer: **corrosion** (`corrodeItem`: -1 to a weapon's attack rolls, read by `weaponAttackMods`; -1 to the AC an
  armor offers, read by `characterACWith`; destroyed at -5 or at AC 10; a magic item spared, `itemIsMagic`; `metalArmor` /
  `nonMetalWeapons` for "a nonmagical metal object") from a hit (`corrodeArmorOnHit` in `hitAfterDamage`: Gray Ooze, Black Pudding), a
  trait the attacker touches (`corrodeOnContact`, stage 8 of `runCharacterHitTail`: Corrosive Form, the ammunition destroyed) and a
  failed save (`saveEffect.ItemPenalty`, `corrodeCarriedObject`: Rust Monster Antennae); Mending removes it (`itemRepairSpells`,
  `mendItem`). Go: `TestPostgresItemCorrosion`.
- **An unidentified magic item** (owner, Nov 24; `cmd/server/item_identity_2024.go`): the item keeps its real name and fields (every rule reads it as
  any item) with `unidentified` and `appears_as`, given by the GM (`POST /api/gm/give-item`'s `unidentified` and `appears_as`; it stacks only with the same
  unknown item). What a player reads of an item is `playerItemName` / `playerItemView` (its look, where it is, how many, its weight; no magic field) and
  `shownItemName` / `shownNameIn` for a name in the hand, armor or attunement columns; `inventoryAsRead` / `readerKnowsItems` give the sheet's
  inventory as it is to the character's GM only. On it: the sheet (inventory, hands, armor, `wornItemsView`), `describeItem` (the equipment page and its
  replies), `carriedView` (my-turn, the short view), my-turn's held weapons, `inventoryWeight`, the ground (`dropToGround` writes the look, the bundle
  keeps the item), the give-item log line, the portrait prompt, setup's held weapon. Readers that would tell what it is leave it out: the item reminders
  (healing potions, scrolls), `gearReminders`, `autoEquipArmor`, `equipPlan` and setup's draw suggestion, feature words, the shop (`sellOffers`, refused
  by `sellBlocked`). **By its look** (stage 2): `findItem` matches `appearsAs`, a description `lookInText`; equipping or wearing it stores the item's own name; attuning, working it and
  casting from it (`itemCastOptions`) wait until it is known; a potion is drunk. **Identifying** (`item_identify_2024.go`): `identifyItem` is the one writer that makes it
  known, `identifiedLine` the one wording; routes: Identify (`itemLearningSpells`, `identifyBySpell`), a Short Rest's `study_item`, a taste (`tastePotion`), the GM's
  `POST /api/gm/identify-item`. A held unidentified weapon's +N is counted by the roll and left out of every player view of its bonus (`weaponMods.PlusUnknown`, `asPlayerKnows`: the sheet's attack lines, the quick sheet, the off-hand note). Go: `TestPostgresUnidentifiedItemEverywhereAPlayerReads`,
  `TestPostgresUnidentifiedItemByItsLookInEveryCommand`, `TestPostgresIdentifyingAnItemOnEveryRoute`.
- **A condition's second stage** (SRD 5.2.1 Sleep; a monster's "Second Failure:"): `conditionSave.Then` / `ThenRounds` /
  `ThenEndsOnDamage` / `ThenMagicalSleep` / `ThenRepeats` on the record's repeated save; `condition_turns.go` turns the record into the
  second condition on a failed repeat (with no end for "Petrified instead of the Restrained condition": Basilisk, Gorgon, Medusa; keeping
  the repeated save for "After 1 minute, it succeeds automatically": the silver dragons). A spell's stage is a row of `spellStages` (`endSaveFor`, `spell_effects.go`), read by a character's and a monster's
  cast; a monster text's is read by `readSecondFailure` (`monster_effects_2024.go`). An Unconscious that "ends if it takes damage" is
  `notesEndsOnDamage`, ended by `wakeOnDamageSleep` (which also ends a monster's cast of Sleep, `sourceIsSpell`). A monster's cast of
  a spell that ends conditions reads `spellEndsConditions` (`monsterCastEndsConditions`; a heal ends them first in
  `monsterCastHealing`). Go: `TestPostgresSleepSecondFailure`, `TestPostgresSecondFailureStages`, `TestPostgresMonsterCastEndsConditions`.
- **Monster attack damage definitions:** parseMonsterAttack and prepareMonsterAttack
  in cmd/server/monster_damage_choice_2024.go: fixed dice, flat damage, a type chosen for a trait (Half-Dragon),
  secondary damage, validation and refusal. oldStyleActions is a storage adapter;
  companionRows and prepareCompanionPlan adapt the same definition for companions,
  familiars, item companions and Wild Shape. No other consumer parses stat-block
  hit damage. game.NormalizeDice, game.ParseDice, game.FlatBonus and the existing
  game damage rollers own signed dice arithmetic. Unsupported/non-damaging hit
  effects are explicitly GM-adjudicated; no fallback damage is rolled.
Add to the owner, never beside it. When you give another rule one owner, add it to this list.
- **Monster text patterns serve SRD wording** (owner, Nov 21: SRD 5.2.1 only): `monster_pattern_guard_2024_test.go`. Every package-level
  pattern of a stat-block reader (`monsterTextFile`) is in `monsterTextPatterns` (matched against every SRD stat block, cut into entries,
  sentences, sections and clauses by `srdTextPieces`, or a named `patternWitnesses` entry: an SRD entry's own words, or an invented sentence
  a named test uses) or in `notMonsterText` (stored rows, request text); one built inside a function is in `localMonsterPatterns`.
  `TestMonsterPatternsServeSRDWording`, `TestEveryMonsterPatternIsListed`. A new rule is written for SRD wording, never for book text.
  Every branch of every alternation is held to the same check (`TestMonsterPatternBranchesServeSRDWording`, split on the source text:
  `alternationVariants`); lists of game vocabulary are exempt (`patternVocabulary`), and only a refusal may keep a branch with no SRD
  wording, with an invented witness (`branchWitnesses`).
- **The coverage of every SRD stat block sentence:** `srd_sentence_coverage_2024_test.go` (`srdSentenceCoverage`, `entryCoverage`): each
  sentence of the 330 stat blocks follows the server's route (trait table, attack owner, save owner, the resolver's branches) and is
  applied by a named rule or shown to the GM; `TestSRDMonsterSentenceCoverage` fails on a silent sentence whose family isn't in
  `srdUnhandledFamilies` (the work list; empty now). The family table is `docs/SRD_MONSTER_COVERAGE.md` (`SRD_COVERAGE_OUT`). What a save
  entry's rules don't read outside its sections is `saveSetupText` (`saveEffect.Setup`, shown whatever the result), a multi-effect
  entry's intro `saveOptionsIntro`, a cast's riders `castRiders`: all shown to the GM. What an owner applies is never repeated to the GM:
  a Legendary Action's once-a-turn sentence (`legendaryOnceSentenceRe`, LAOnce's), a judged damage alternative (`judgedAlternativeRe`),
  an entry that is only its creature's move (`onlyOwnMove`); a hit sentence that waits on a later result goes to the GM alone, the hit's
  other riders still apply (`parseHitRider`), and so does a sentence that lasts only while a condition the waiting one gives
  (`dependsOnDeferred`: "While Poisoned, the target also has the Paralyzed condition" after "If this damage reduces the target to 0 Hit
  Points, ..."; "Until the grapple ends, ..." after "can give it the Grappled condition ... instead of dealing damage"). What a hit does
  when it reduced its target to 0 Hit Points is `droppedToZeroOnHit` in `hitAfterDamage` (`hitDroppedToZero`; Stable with the
  conditions: `dropRiderRe`, Phase Spider, Vampire Familiar; death: `dieOnDropRe`, Gibbering Mouther, Mummy). A "uses <entry>" in a
  clause that says when an effect ends never calls that entry (`usesAnotherEntry`, Will-o'-Wisp Vanish). A condition that waits on an ability
  score reaching 0 ("If this reduces the target's Strength to 0, the target has the Unconscious condition") is deferred the same way
  (`hitRiderDeferredRe`, read after `stripAbilityDecrease`), never given with every hit; a Spellcasting cast that names no target gives its
  day use back (`blockedBeforeRoll`). Go: `TestOwnersAppliedNotRepeatedToTheGM`, `TestPostgresHitThatDropsToZero`,
  `TestPostgresScoreToZeroConditionIsNotGivenOnEveryHit`.
  **The early-game playtest set** (owner, Nov 22: the monsters of CR 0 to 1, then CR 0 to 3, then CR 0 to 6, then CR 0 to 11, then CR 0 to 30: all 330 stat blocks, 1318 entries
  with every Legendary Action; the only target until the owner says otherwise): `TestSRDEarlyGameCoverage` (its table, `docs/SRD_EARLY_GAME_COVERAGE.md`, `SRD_EARLY_OUT`) and the route test
  `TestPostgresEarlyGameEveryEntry`: every action, Bonus Action and Reaction through narrate's monster_action at a character, with every
  option its entry offers in `use` and the setup its gate needs, what is stored read back; every trait in the GM's view of the fight.
- **Attack rolls:** `game.AttackRoll` (`game/attack.go`) is the rule of an attack roll (Advantage, Disadvantage and how
  they cancel, natural 1 and 20, Critical Hits, the wording of the result line). `attackCtx` and the `attackSources`
  table (`cmd/server/attack_2024.go`) decide what gives Advantage or Disadvantage, the bonuses, the target's Armor
  Class and what blocks an attack. Every attack in the server (a character's, a monster's, a spell's, a companion's, an
  item's) builds an `attackCtx` and calls `roll()`. A new source of Advantage or Disadvantage is one row in
  `attackSources`. Never roll a d20 for an attack anywhere else. An effect that depends on the outcome (a Weapon Mastery,
  Sneak Attack, a smite) is told after the outcome and only when it happens, never as a note written before the roll.
  **Whether the attacker can see the target** is `attackCtx.attackerSeesTarget` (Blinded without Blindsight in reach, an Invisible
  target, an area or the light): Faerie Fire's Advantage needs it, and its two legs are the can't-see Disadvantage rows
  (`TestPostgresFaerieFireNeedsAnAttackerWhoSees`).
  **A character's weapon attack bonus and damage modifier** (the ability used, proficiency, a magic weapon's +N, Archery) is
  `weaponAttackMods` (`cmd/server/weapon_attack_2024.go`): the main and off-hand attacks, the opportunity attack and the sheet's attack
  lines (with the breakdown, `toHit`; every weapon the character has, the ones in hand first, the others marked carried: the owner, Nov 16) read it; what belongs to one moment (Rage, magic ammunition, Sacred Weapon) stays with the attack
  (feedback log 38; `TestPostgresSheetAttackBonusIsTheAttacksOwn`).
  **The attacker's line** is `game.AttackRoll.HeadForAttacker` (the total, the d20 and what was added, never the Armor Class),
  through `LineForAttacker` or, for a recorded attack, `attackHead` (`cmd/server/attack_target.go`); the GM's line is
  `Line`. `RollInfo` holds only what the roll added besides. `TestNoOtherAttackerLine` checks that no handler writes one.
- **On-hit riders** (extra damage "whenever you hit it with an attack roll": Hex, Hunter's Mark): `hitRiderRules` / `hitRiders`
  (`cmd/server/hit_riders_2024.go`), rolled after the outcome and only on a hit, each with its own damage type. Every attack route of a
  character hands it the hit: `resolveAttackOnMonster` (every weapon attack and Unarmed Strike on a monster, `ridersOnMonster`), a spell
  attack and each beam of Eldritch Blast and Scorching Ray (`spell_resolution.go`: each beam's line is `LineForAttacker`), a spell attack
  at a character (`damageCharacterWithRiders`), Spiritual Weapon and Flame Blade, the items whose roll is the character's, a Wild Shape
  form's attack (`hitWithRiders`). A new rider is one row. `TestEveryCharacterAttackRouteGetsTheHitRiders` (go/ast) fails on a function
  that makes a character's attack roll without it; `TestNoOtherAttackerLine` also fails on a roll whose line is thrown away; Postgres:
  `TestPostgresHitRidersOnEveryAttackRoute` (feedback log 65).
- **A heal or a restoring spell aimed at the dead** (a dead creature is an object): `livingTargetRefusal`
  (`cmd/server/living_target_2024.go`), asked once at the start of `resolveAction` (every route: POST /api/action, a pending turn's step,
  a readied action, a stand-in) before anything is spent, so a pending turn takes its fallback. Which spells: `spellRestores` (the spell
  data's healing and `restoringSpells`; `revivalSpells` never); which features: the action table's `heals` tag; whom a spell that helps is
  aimed at: `spellAllyAim` (`spellAllyTargets` its IDs): the request's targets (a negative `target_id`: a creature of the fight, healed by the monster Hit Point owner), else every character the description names, else the caster only when the description names no one else (`describesOthers`); creatures it names that the server doesn't track (NPCs) are the GM's (`othersNote`, I-BRI-24); read by the healing spells, Lesser and Greater Restoration, Spare the Dying, the conditions a spell ends and Blessed Healer; a potion given to an
  ally and the steed's Healing Touch ask `deadTargetRefusal`. **How many creatures it reaches** is `healTargetLimit` (`monster_cast_effects_2024.go`: "up to six creatures", none for an area, else one), read by a monster's cast and a character's: `allyAimRefusal`, refuses a cast aimed at more (the request's targets, or the characters a description names when the request names none: I-BRI-31) before anything is spent. It and the refusal of a smite sent as a cast are `castAimProblem`, asked by `livingTargetRefusal` and, with the step's own targets (`stepAllyAim`), by `checkTurnSteps` when a turn is sent ahead: refused then, nothing saved; a target that is dead then is a warning (ticket #48). Postgres: `TestPostgresSubmittedCastIsCheckedForItsAim`, `TestPostgresHealingRefusesTheDead` (feedback log 67), `TestPostgresHealAimedAtMoreThanTheSpellReaches`, `TestPostgresHealTargetLimitOverTheRestoringSpells`.
- **Saving throws:** `game.SavingThrow` (`game/save.go`) is the rule of a saving throw (Advantage, Disadvantage and how they
  cancel, the total against the DC, no meaning for a natural 1 or 20, an automatic failure or success, a Death Saving Throw)
  and its wordings: `Line` / `Clause` / `Tail` for the GM's log (player_text.go hides their numbers) and `ForSaver` for the
  saver's own reply. `saveCtx` with the `saveSources` and `saveAdjusts` tables (`cmd/server/save_2024.go`) decides what gives
  Advantage, Disadvantage or an automatic failure and what is added (conditions, Danger Sense, species traits, Haste, Bless,
  Aura of Protection, magic items, cover, Exhaustion ...); `saveModifier` is the only saving throw modifier; `roll` applies
  Halfling Luck, Heroic Inspiration, the Luck Blade and Indomitable Might, `resist` a monster's Legendary Resistance. Every
  save (a character's, a monster's, a death save, the GM's call) builds a `saveCtx` or calls `creatureSave`. A new source is
  one row. Never roll a d20 for a save anywhere else; `TestNoOtherSaveRoll` lists every other d20 in the server.
  `creatureSave`, `monsterSaveFor`, `monsterSaveRoll` and `monsterSpellSave(For)` return the `game.SaveResult`: a message about a
  save uses its wordings (`LineAgainst` keeps the DC visible when the reader's own feature forces the save), never a line of its own
  from the total and the DC, so it always says why a save had Advantage or Disadvantage; `TestNoSaveLineByHand` checks (HANDOFF item 24).
  **A saving throw's damage** is `saveDamageFor` (`evasion_2024.go`: `game.SaveDamage`, half or none on a success, with the creature's Evasion from
  `creatureEvasion`, none on a success and half on a failure, only for an effect that allows half): every route that deals a save's damage, a spell's,
  a stat block's, an item's, a feature's (fix plan phase 5, step 45, R16: 16 routes halved it by hand); a companion's save reads its own trait.
  `TestNoSaveDamageByHand` fails on a halving under a save's success elsewhere. Go: `TestPostgresEvasionOnEverySaveRoute` (I-WL-6).
- **Ability checks:** `checkCtx` and `checkCtx.sources` (`cmd/server/check_2024.go`) decide what gives an ability check Advantage or
  Disadvantage, for a character, a monster or a companion (every creature: Poisoned, Frightened while its source is in sight on the battle
  map, a `disadv_checks` rider, Sunlight Sensitivity, a damage-triggered rider such as Aversion to Fire, the holder's own words when escaping
  its grapple (Mimic); a character's own: Charmed target, Remarkable Athlete, Supreme Sneak, Boots of Elvenkind, armor, Large Form, Powerful
  Build, Help, travel pace, items, Foresight, Enhance Ability, Reduce; Hex's chosen ability is the target's `hex_checks` record, `castHexChecks`, ended with the caster's Concentration); `rollCheckD20` is the one check d20 and cancels them;
  `checkExhaustion` is the -2 per level for any creature; the bonus stays `checkBonus`. "Disadvantage on attack rolls and ability checks
  until ..." and "While Deafened, the target also has Disadvantage on ability checks and attack rolls" give the marker `disadv_checks`
  (`readDisadvantage`, `lastingEffects.DisadvChecks`). `checkCtx.roll()` asks the sources and rolls (`checkRoll`: the d20s, how it was
  rolled, why, and Exhaustion's `Penalty`); `checkWhy.note()` is the bracket every reply carries; `spellcastingCheck` is a caster's
  ability check (Dispel Magic). Every check route is on it: the GM's skill, tool, contested and group checks, the condition escape, the
  detach action, the GM's grapple escape, both Hide actions, Search / Study / Influence (a recorded attitude is `checkCtx.attitude`;
  an unknown one waits for the GM's ruling and is rolled then: `rollInfluence`, `influence_2024.go`), Stabilize, Fast Hands, the jump landing, the Sphere of Annihilation, a Spell Scroll's
  checks and Dispel Magic (the GM route and the spells it ends); a source a route alone knows is `checkCtx.advFrom`.
  Never roll a check's d20 anywhere else. Go: `TestPostgresCheckSourcesOnEveryRoute`, `TestNoOtherCheckRoll`.
  **What changes a check after its roll** (fix plan phase 5, step 46, code review R18) is `checkRoll.resolve` (`checkCtx.rollWith` with a
  `checkAfter`: the route's bonus, the DC, Reliable Talent, use of Heroic Inspiration), in `saveCtx.roll`'s order: Halfling Luck, Reliable Talent,
  Heroic Inspiration (spent once the roll is made, after every refusal, `spendHeroicInspiration`; a failure is rolled again), the Luck Blade, then
  Indomitable Might last; a reroll goes through Glibness's floor, Halfling Luck and Reliable Talent again. `checkResult.dice` / `afterNote` /
  `rollWords` are its wordings, `checkReply` / `checkRefusals` / `peerlessUse` the GM-called checks' reply and refusals. Every route above is on it.
  Go: `TestPostgresOneAfterRollStage`, `TestNoOtherCheckBonusOrAfterRoll`.
- **An effect a stat block puts on a creature that is not a rules condition** (`cmd/server/effect_records_2024.go`): a record of a kind in the one
  condition store, read once by `saveEffect.readEffects` (called by `readRider`, so a failed save and a hit alike), written by
  `giveEffects` (in `giveConditions`) and read by every owner it changes: `d20_minus:1d6` (Giggling Magic: "the target rolls 1d6 whenever it
  makes an ability check or attack roll and subtracts the number rolled from the D20 Test", until the end of its next turn) is rolled by the
  check owner (`checkWhy.Penalty`, which every check route subtracts: Exhaustion's -2 per level is there too) and an `attackCtx.gather`
  adjustment; `weakened:1d6` (Weakening Breath: Disadvantage on Strength-based D20 Tests, the die off its damage rolls, a repeated save and
  1 minute) is a Disadvantage row in `attackSources` (the attack's `strength` flag: a character's `weaponAttackMods.UsesStrength`, a stat
  block's `monsterAttackIsStrength`), `saveSources` and `checkCtx.sources`, and `damageRollAdjust` after every attack damage roll (it also
  holds Enlarge and Reduce: nothing calls `enlargeHit` but it; `TestDamageRollsAskTheAdjust` lists the routes). "each creature that isn't
  currently affected by this breath" is `affectedBySource`, a gate on the targets. A new kind is one row (a pattern in
  `monsterTextPatterns`, a record name, the owner's reader). Go: `TestPostgresD20RidersOnEveryRoute`, `TestDamageRollsAskTheAdjust`.
- **A curse's key** (fix plan phase 4, step 38; `toolbox_more_2024.go`): a character's curse follows the character (`curseKey`: kept under campaign 0,
  read in any campaign: `curseInCampaign`); a monster's is its fight's and ends with it (`clearMonsterCursesIn`). Go: `TestPostgresCurseFollowsItsCharacter`.
- **A curse or a wound a stat block gives** (`cmd/server/curse_records_2024.go`, `wound_records_2024.go`; the same records as the effects above, read by
  `readRider` for a hit and a failed save alike): a `cursed` record whose Detail is its flags (`no_regain`: `cantRegainHP`; `short_rest` and
  `long_rest`: `restBenefit`, which the Short and Long Rest handlers ask after the time has passed; `lycanthropy`: what the GM is told), ended by
  its time or by Remove Curse and Greater Restoration (`endCursesBySpell`), and kept through a fight and a Long Rest (`keptRecordKinds`); the
  conditions of "Until the curse ends, the target has the Charmed and Poisoned conditions" end with it (`saveEffect.CurseLinked`). "If the
  target is a Humanoid" is `saveEffect.OnlyType`, a gate on the targets in `applySaveEffect` (no save for another type). A `wounded` record
  (infernal wound) holds the Hit Points lost at the start of each of its turns (`woundTurnStart`, stage 7 of the turn pipeline: lost, not
  damage), lasts its minute, is closed by a spell that restores Hit Points (`endWoundsBySpell`, in `endSpellConditions`) or by the Wisdom
  (Medicine) check its record carries (POST /api/conditions/escape; `conditionEscape.Adjacent`: `target_id` names a character within 5 feet),
  and "doesn't already have an infernal wound" is `saveEffect.NotHolding` (no save). **A curse's Hit Point maximum** (Mummy: "its Hit Point maximum doesn't return to normal when finishing a Long Rest, and ... decreases by 10 (3d6) every 24 hours that elapse"): the
  record's flag `hpmax=3d6@<story round>` (`curseHPMaxRe`); `cursedHPMaxTick` (called by `passSpellTimeOn` after the story clock moves) claims each full 24 story hours on the
  record and reduces the maximum through `reduceCursedMaxHP` into `max_hp_cursed`, which a Long Rest (`restoreAllHP`) does not give back; the record's end
  (`conditionChange.remove`) moves it into the ordinary reduction (`releaseCursedMaxHP`), returned at the next Long Rest; a maximum reduced to 0 is a death. A creature is cursed once (a second hit starts no second count: `holdsHPMaxCurse`); the days count on the campaign's story clock, which only the GM's
  pass-time, travel and rests move (`restOnStoryClock`: a Long Rest 8 hours, a Short Rest 1, once for a party resting together), on the campaign the creature is in (the stamp carries its campaign: a creature that moves to another campaign starts counting again
  there); a cursed creature's Long Rest returns Life Drain's part of the maximum but no Hit Points (`restoreAllHP` asks `cantRegainHP`). Go:
  `TestPostgresMummyCurseHitPointMaximum`, `TestPostgresMummyCurseEdges`. **"Or until the incubus dies"** (owner, Dec 1): the curse records its
  source's lasting identity (`until_dies=<creature_id>`, `lastingCreatureID`); the creature's death (`monsterDiedIn` → `curseEndsAtDeathIn`) is ended by the
  death owner after the request (`endCursesAtDeath`); a source the fight made by itself is told to the GM. **The curse of lycanthropy**
  (`lycanthropy_2024.go`): the flag names the cursing stat block and Hit Points (`lycanthropy=<key>@10`); a character at 0 is kept at them by a
  `dropRescues` row (`lycanthropyRescue`, once: a turned creature that drops again drops), takes the creature's whole stat block through the character form owner
  (`takeForm` / `leaveFormIn`, `wild_shape_2024.go`, shared with Wild Shape and Polymorph, kind `formBecomes`; no time limit; it ends at 0 Hit Points and with the
  curse, in the condition owner's `remove`) and is under the GM's control (`gm_controlled` record tied to the curse, read by `cantActBecause`; an open
  item); its turn is the GM's (`needGM` in `turnNeedOf`: the walk stops with `gm_plays`, the GM plays it with combat/stand-in or round/stand-in at any time, past
  the action gate that refuses its player; owner, Dec 1); a monster takes the stat block (`monsterDropRescue`, `exactDamageFortitude`). **The Aboleth's curse** is the underwater owner's (below).
  Go: `TestPostgresStatBlockCursesOnEveryTarget`, `TestPostgresInfernalWoundOnEveryTarget`, `TestPostgresIncubusCurseEndsAtItsDeath`,
  `TestPostgresLycanthropyAtZeroHitPoints`.
- **What a stat block does only underwater** (owner, Dec 1; `cmd/server/underwater_rules_2024.go`): the one underwater state is the scene's (the GM's
  `POST /api/gm/underwater`, `isUnderwaterCombat`, which the Underwater Combat rules read). An entry whose words work only underwater
  (`underwaterOnlyRe`) is refused out of water (`underwaterRefusal` in `monsterEntryRefusal`); a trait that opens with "While underwater, ..." is the
  end-of-turn aura owner's underwater and nothing out of water (`auraTextNow`, also in `traitRuleFor`: Mucus Cloud); the Aboleth's curse keeps Hit
  Points from returning out of water (`no_regain_dry`, `cantRegainHP`) and deals its damage per 10 story minutes out of water (`dryCurseTick`, beside
  `cursedHPMaxTick`; the moisture is the GM's). Go: `TestPostgresUnderwaterStateRules`.
- **A character in a creature's form** (owner, Dec 1; `cmd/server/creature_form_2024.go`): `characterForm` / `characterFormStats` are the one answer to which stat
  block a character is in (Wild Shape, Polymorph, a curse of lycanthropy; an SRD or a compendium stat block) and what of it replaces the character's, by the kind
  the form owner records (`takeForm` / `enterFormStats`, `wild_shape_saved`'s `kind`): `formWildShape` keeps Intelligence, Wisdom, Charisma, proficiencies (the
  higher modifier) and type; `formPolymorph` takes every score and the stat block's saves and skills and keeps its type; `formBecomes` takes the whole stat block,
  type too. Every kind takes the stat block's Speed (`characterBaseSpeed`, the swim and fly checks), senses (`getCharacterVision`), damage defenses
  (`applyDamageResistance`) and condition immunities (a row of the condition immunity table). **A form's attacks** are planned by the one Multiattack reader
  (`formAttackPlan` on `readMultiattack`: the attacks the description names with their counts, a replacement option, a choice the text leaves asked for).
  `TestNoOtherFormStatRead`; Go: `TestFormAttackPlan`, `TestPostgresCharacterFormTakesItsStatBlock`.
- **A character's portrait** (the photo on its sheet): `cmd/server/portrait_2024.go` is the one owner of what it may be (`checkPortraitImage`: not empty, up to
  5 MB, a PNG, JPEG or WebP that decodes, each side 32 to 4096 pixels, a note when the sheet's 4:5 frame will crop it), of reading `image_base64`
  (`decodePortraitBase64`) and of the writes (`savePortrait`, `clearPortrait`). The owner's route (POST, PUT and DELETE `/api/characters/{id}/portrait`,
  `character_profile.go`) and the administrator's (POST, PUT and DELETE `/api/admin/characters/{id}/portrait`, `admin_portrait_2024.go`, written to
  the admin change log with its note; the admin page's Portrait card adds, replaces and removes) both go through them; `TestNoOtherPortraitWriter`
  fails on any other write of the avatar columns. Go: `TestPostgresAdminPortrait`.
- **A campaign's background picture** (the scene behind the Live Table's header; owner, Nov 23): `cmd/server/campaign_background_2024.go` is the one owner. What a
  picture may be is `checkImage` with an `imageRule` (`portrait_2024.go`: the portrait's `portraitRule` and the background's `backgroundRule`, 320 to 4096 pixels, up to 5 MB,
  a note when a tall picture will be cropped); the writes are `saveBackground` / `clearBackground` (`lobbies.background_*`), and `backgroundURL` is what the page shows (the
  campaign's own with its change time, else the default dragon `defaultBackground`). The administrator's route (POST, PUT and DELETE `/api/admin/campaigns/{id}/background`,
  `handleAdminBackground`, written to the admin change log; the campaign page's Background card in the admin page) sets it; the public image is GET `/api/campaigns/{id}/background`
  (gated like every read under `/api/campaigns/{id}/`: a private campaign's picture is private). The admin editor never sends the bytes (`editorColumns`). Go:
  What is stored is `normalizeBackground` (owner, Nov 26: "lock it at 1920x1080 and convert the upload to WebP"): any accepted picture scaled to cover 1920 by 1080, the overflow cropped evenly, written as a lossy WebP (`backgroundQuality`, about 100 to 200 KB; the encoder is `gen2brain/webp`, libwebp compiled to WebAssembly, so the build stays `CGO_ENABLED=0`); backgrounds stored before it are left as they were. A picture's pixels are read only by `decodePicture` (`token_normalize_2024.go`: a WebP through `golang.org/x/image/webp`, which reads lossless exactly; the encoder's own reader registers with `image.Decode` too and shifted colors; `TestNoOtherPictureDecode`). `TestPostgresAdminCampaignBackground`, `TestNoOtherBackgroundWriter`.
- **A campaign's background from the library** (owner, Nov 26: backgrounds an agent selects when creating a campaign, tagged to help it choose, never named after a campaign or a book; owner, Dec 15: a description is the scene alone, with no opening line, and `seedBackgroundLibrary` removes the line an untouched shipped picture once carried; the key, title and scene name no book;
  `cmd/server/background_library_2024.go`): the table `background_library` (key, a describing title, a sentence for the GM, tags from the one vocabulary `bgVocabulary`:
  place, mood, light, features; the picture as every background is stored, 1920 by 1080 lossy WebP, and a 480 by 270 thumbnail), seeded from `data/backgrounds`
  (`library.json` and the WebP files) by `seedBackgroundLibrary` once per entry (an entry already there keeps the administrator's edits). A campaign's pick is
  `lobbies.background_key`, written only by `setLibraryBackground` (a retired or unknown key is the refusal `bgUnknown`); `backgroundURL` shows the administrator's
  upload, else the pick, else the default. `matchBackgrounds` / `bgScore` rank the library for a campaign's words (`bgWordHints`) and asked tags; `pickBackground` is the
  server's pick when creation names none. Routes: GET `/api/background-pictures` (renamed from `/api/backgrounds`, C7), the pictures at `/backgrounds/{key}.webp` and `.thumb.webp`, creation's `background`, the GM's
  POST `/api/campaigns/{id}/background`, the admin's `{"library": key}` on `/api/admin/campaigns/{id}/background` and `/api/admin/backgrounds` (add, edit, retire; the
  admin page's Background card and its Background library under the Campaigns tab). Go: `TestBackgroundLibraryData` (no book or campaign name in a key, title or
  description), `TestBackgroundScore`, `TestPostgresBackgroundLibrary`.
- **A GM-built monster's token and stat block** (owner, Nov 24): `cmd/server/monster_token_2024.go` owns the token of a compendium monster
  (`custom_monsters.token*`): `monsterTokenRule` (an `imageRule` with `Square`: a square PNG, JPEG or WebP, 128 to 2048 px, 3 MB; `checkImage` reads a WebP's
  size with `webpSize`; the admin page's own size check says the same, `TestAdminPageTokenLimitIsTheRules`) and `monsterTokenRuleText`, the words every builder reply gives as `token_rule`; `saveMonsterToken` / `clearMonsterToken`
  (`TestNoOtherMonsterTokenWriter`), from the GM's `POST|DELETE /api/gm/compendium/monsters/token` and the admin's `/api/admin/monsters/{key}/token`
  (`putMonsterToken`, both); an edit's new version keeps it (`copyMonsterTokenIn`). What is stored is `normalizeToken` (`token_normalize_2024.go`, read by `putMonsterToken` for both routes): a PNG, JPEG or WebP becomes a lossless WebP of at most 192 px a side
  (`tokenStoredPx`; scaled down by averaging, never enlarged, tags dropped, the reply says so; a WebP already that small stays as it came; the WebP reader and writer are
  `golang.org/x/image` and `nativewebp`), and `custom_monsters.token_px` records the side it was stored at: `convertStoredTokens` (run at each start) brings every token with no
  recorded side to the rule once, through `saveMonsterToken`, and leaves a damaged one alone (`TestPostgresStoredTokensAreConvertedOnce`). `monsterTokenURL` answers for an SRD slug and a `custom:` key
  alike (the encounter stage). **The stat block** is `statBlockHTML` (`statblock_view_2024.go`, the character sheet's components, each sentence
  marked Server or GM from `entryVerdicts`): the GM's page `GET /monsters/custom/{key}` opens only with `statBlockLink` (signed, 24 hours;
  `stat_block_url` in the builder's replies), the admin's Monsters tab frames `statBlockDocument` (`admin_monsters_2024.go`). Image uploads'
  body size is `bodyLimitFor` (portrait, background, token). Go: `TestPostgresMonsterTokens`, `TestPostgresStatBlockPage`, `TestPostgresAdminMonsters`.
- **The creatures a story line shows** (owner, Nov 24; `cmd/server/story_creatures_2024.go`): a log record carries them (`actions.creatures`,
  written by `writeActionShowing`, read back as `actionRecord.Creatures`), never guessed from the prose. The GM names them with narrate's `appearing`
  (`resolveShownCreatures`: a creature of the fight, an SRD monster, a compendium monster; an unknown name refuses the request, nothing recorded:
  `appearing_unknown`); without `appearing`, the creatures its words name (`creaturesNamedIn`: the fight's and the GM's own compendium monsters, whole words, singular or plural; never the SRD catalogue at large; `[]` for none); a monster's own turn carries its creature (`fightCreature`). `storyCreaturesOf` is what a page shows (only those with a token,
  from `monsterTokenURL`): the story reader (larger at a creature's first passage of a chapter, `storyChapters`) and the chronicle; my-turn names them
  (`gm_says_appearing`, the short view's events). Go: `TestPostgresNarrateRecordsWhoAppears`, `TestPostgresStoryShowsTheCreatures`.
- **A human's pins** (owner, Nov 24; `cmd/server/pins_2024.go`): the pin button (`pinButton`) on a campaign page and a character sheet sets a browser
  cookie; `pinnedCampaign` / `pinnedCharacter` are the one reading (a pin that no longer works is cleared and the page says so), asked first by
  `featuredCampaign` (the Live tab) and the Character tab. Go: `TestPostgresPinsOpenTheTabs`.
- **The 18 skills:** `game/skills.go`.
- **Expertise:** `game/expertise.go`, with its database side in `cmd/server/expertise_2024.go`.
- **Which feats a character can take:** `cmd/server/feats_2024.go` (`featRefusal`, `featsOpenTo`, `featTakerOf`, `featHowTo`).
  **A feat's choices** (Skilled, Magic Initiate) are checked by `resolveFeat` (`cmd/server/origins.go`) at creation and in the
  feat request (`takeOriginFeat`), and recorded in the origin record with their source; what they give comes from
  `originFeat.grants`. A Fighting Style feat taken with an Ability Score Improvement is one more Fighting Style (the
  `more` count of the Fighting Style row in `choiceDefs`).
- **The choices a character makes after creation:** `choiceDefs` (`cmd/server/choices_2024.go`): who has each choice, how
  many picks at each class level, how picks are counted, the request, the setup step. The level-up note, the sheet's
  `to_finish`, `GET /setup` and the level-up notice are made from it. A feature that picks one option from a list is a
  row in `featurePicks` (`cmd/server/feature_picks_2024.go`); both pick requests and character creation read it.
- **Reading a player's answer (a name or a slug):** `game.Key` (`game/match.go`) is the one fold: case, spaces, hyphens,
  underscores, "/" and apostrophes. `game.Match` matches an answer to a list of options; `game.Slug` gives the hyphen
  form spells and monsters are stored in; `lookupSpell` (a wizard's name in front of a spell, as a stat block writes it, reads as the SRD's: "Tasha's hideous laughter" is Hideous Laughter) and `game.LookupSubclass`, `game.AbilityKey` and
  `game.FindTool` are built on it. Don't write another fold.
- **The spells a character already has:** `spellsHeld` (`cmd/server/prepared_spells_2024.go`).
- **When a class changes its prepared spells and cantrips:** `spellChanges` (`cmd/server/prepared_spells_2024.go`, SRD 5.2.1: a Wizard
  replaces a cantrip after a Long Rest, the other cantrip casters on gaining a level): the level-up and Long Rest grants, the refusal of
  a change too many (`spellChangeRule`) and `spellChangeSummary`, which skill.md and the prepare request's reference say word for word
  (`TestSpellChangeSummaryInGuides`). **The Long Rest's window to change prepared spells** (owner, Nov 29): `spellChangeWindowNote` is what the
  rest's reply (`spell_change`) and my-turn (`spell_change_open`) say: send the whole new list in one request; `closeRestWindows` ends it at
  the character's next game action (`resolveAction`, `handleAction`; never a refusal or talk). Go: `TestPostgresSpellChangeWindowIsToldAndCloses`.
  **When a choice a character has made can change** (owner, Dec 1, G2; `rest_choices_2024.go`): each feature whose choice can change names it in the class data
  (`change_choice`) and says when in its own SRD 5.2.1 sentence, read once by `changeTimingOf` (after a Long Rest, a Short Rest, either, or on gaining a level in its
  class: `changeRulesOf`). A rest that gives its benefits (`openRestChoices`) and every level gain (`applyLevelGain`) open those windows (`openChangeWindows`,
  `characters.rest_choices_open`); every route that replaces a pick asks `changeAllowed` before anything changes and closes the window as it changes
  (`takeChangeWindow`, `takeChangeWindowIn`, `claimRestChoice`; 409 `swap_not_yet` and the route's own code otherwise); the next game action closes what is left
  (`closeRestWindows`); before the campaign starts every choice is corrected freely (`inCharacterSetup`). On it: Fighting Style, Eldritch Invocations, Metamagic (its
  `replace`), Mystic Arcanum, Weapon Masteries, Spell Mastery, Memorize Spell, Wild Shape forms, the feature picks (Hunter's Prey, Defensive Tactics, the land type: their
  `again` words agree with the class data) and Fiendish Resilience (`fiendishResilienceView`); `changeRequests` is what the rest's and the level-up's reply tell. The old
  flags (`fighting_style_level`, `invocation_swap_level`, `mastery_swap_used`, `mastery_swap_ready`, `memorize_ready`, `wild_shape_swap_ready`, `hunter_swaps`) are
  no longer read or written. Go: `TestChangeRulesFromTheClassData`, `TestPostgresEveryChoiceChangesOnlyWhenItsRuleSays`, `TestPostgresFiendishResilienceAfterARest`.
- **A progression step is claimed once** (level-up, XP award, feat, Ability Score Improvement, subclass): its write is one guarded
  statement (the level, the points, the feats list or the empty subclass as the request read them), and Hit Points, points and
  XP are added to what they are then, never overwritten. Two requests at once take the step once; the other gets 409
  (`level_changed`, `feats_changed`, `asi_changed`, `subclass_already_chosen`). `applyLevelGain` (`level_up_2024.go`) applies a
  level only while the character is still at the old one. **`applyLevelGain` is the only level gain** (code review R2, database review D9, Nov 29): the
  player's level-up (`handleCharacterLevelUp`: the owner, the class, the XP or milestone, then the owner; `takeClassLevel`, its copy, is gone), an XP
  award, a milestone, the editors and a start at a higher level; it returns `levelGain` and refuses with `levelChanged` (a lost claim) or `maxLevelReached`,
  apart from a database failure (`answerLevelGainError`). **The highest level** is `game.MaxLevel` (20). An editor's level is `setCharacterLevel` (raise
  through the owner, lower guarded; 1 to 20, `invalidLevel`) and its class `setCharacterClass` (with class_levels, refused while a subclass is set);
  `class_levels` is the one class at the level, written by the database itself (the `characters_one_class` trigger, fix plan phase 4, step 33: no code writes it); a start's money is paid once (`startAtLevel`, a guarded write). Go:
  `TestPostgresNoLevelAboveTheMaximum`, `TestPostgresOneLevelGainOnEveryRoute`, `TestPostgresAdminEditorUsesTheOwners`. Suite: `progression_race_test.py` (audit AUD-07).
- **A character's Hit Points:** `game.TakeDamage`, `game.Heal`, `Vitals.SetHP` / `Revive` / `Kill` / `DeathSave` and
  `game.ConcentrationDC` (`game/hit_points.go`) are the rule (Temporary Hit Points first, never below 0 or above the maximum,
  dropping to 0, damage at 0 = one Death Saving Throw failure or two from a Critical Hit, Instant Death when the damage left after
  0 is at least the maximum, no healing for the dead, healing from 0 resets the saves, the Concentration DC from the damage taken
  after resistance). `cmd/server/hit_points_2024.go` is the only writer: each change locks the row (`changeVitals`, `SELECT ...
  FOR UPDATE`) and writes in one transaction, so changes at once are all counted. `damageHP` (one hit, in one or more damage
  types: resistances, Death Ward inside the transaction, the `dropRescues` table after it, Concentration), `healHP` (options
  `healUpToHalf`, `healOnlyAtZero`, `healOnlyBloodied`: Survivor, `Vitals.Bloodied` read on the locked row), `healCharacter`, `undoDamage` (a hit undone or reduced afterwards), `setHP`, `restoreAllHP`,
  `killCharacter`, `reviveCharacter`, `editVitals` / `editVitalsIn` (an editor's values: the GM's update-character and the admin page send every field of `vitalsFields` there, never as a plain column; `game.Vitals.Edit` is the rule: a maximum of at least 1, a dead character at 0, brought back only with `is_dead` false; `vitalsRefused` changes nothing), `recordDeathSave`, `stabilizeCharacter` (`Vitals.Stabilize`: the Medicine action, Spare the
  Dying; the 1d4 hours start, `startStableHours`), and `changeMaxHP` / `maxHPChange` (the SQL a progression claim includes).
  `handleDamage`, `handleHeal` and `damageCharacter` are thin wrappers. Temporary Hit Points are granted by `grantTempHP`
  (`temp_hp_2024.go`). A new feature that stops a drop to 0 is one row in `dropRescues`. `TestNoOtherHitPointWriter` checks;
  suite: `hp_rule_test.py` (audit AUD-06). **A creature that can't regain Hit Points** is `cantRegainHP`
  (`condition_lasting_effects_2024.go`: a condition's lasting effect, Chill Touch, the Sword of Wounding), read by `healHP`,
  `healMonster` and `healCompanion`; a monster form's own trait stays `catalogForbidsHPGain` (feedback log 63).
- **How a creature looks (its health label):** `game.Vitals.Health` (a character: dead, dying or stable at 0 first, then critical,
  bloodied, wounded, healthy by the share of Hit Points) and `game.MonsterHealth` (a monster or companion: defeated at 0), with
  `game.AtZero` (`game/hit_points.go`). my-turn's party list, own status and enemies, the GM's party view, the spectator view, the
  campaign page's boxes, companions, the GM's monster adjustment and every "looks bloodied" line read it; my-turn's hints follow it
  (`partyHints`, `zeroHPHint`: no help hint for the dead, a Death Saving Throw only for the dying). Feedback log 66 (I-OSR-1, 5);
  Go: `TestHealthLabel`, `TestPostgresHealthLabelsMapAndActionBudget`.
- **A character's Initiative bonus** (besides its Dexterity modifier: the stored bonus, Alert, Exhaustion; no Jack of All Trades, step 46): `initiativeBonus`
  (`combat_handlers.go`), read by the roll at a fight's start and the preview's sheet; the full sheet's `initiative` is `characterInitiative` and the quick
  sheet's the same rule over the party's row (`initiativeBonusFrom`; fix plan phase 6, step 56, G1: the full sheet showed Dexterity alone). Go: `TestPostgresSheetsShowOneInitiative`.
- **Advantage on Initiative, by its source** (`cmd/server/initiative_advantage_2024.go`): `initiativeAdvantage` names what gives it (Feral
  Corwin, Remarkable Athlete, an Ioun Stone of Awareness, a Sentinel Shield, a Weapon of Warning) or ""; combat start rolls with it and its
  note names the source (I-BRA-1, Dec 2: every source was called Feral Instinct). Go: `TestInitiativeAdvantageNamesItsSource`.
- **The attacks an Attack action holds:** `attacksPerAction` (`actions.go`: Extra Attack, or a Pact of the Blade invocation's when
  higher): the Attack action's spending, the action economy views and a pending turn's action budget (`actionBudgetWarning`, with a
  queued Action Surge that has a use left; S-COR-11) read it.
- **A spell cast as a Ritual** (`ritualCastSaid`, `cmd/server/spell_parts.go`): the word "ritual" in the description or the feature word
  "ritual". The cast reads it, and so does a turn step's slot check when the turn is sent (`ptSlotProblem`): a Ritual spell cast as a Ritual
  needs no slot (I-PEM-18, Dec 2: such a step was refused for a slot). A player may also send `"ritual": true` (`actionFields.Ritual`,
  read with the words by `actionFields.ritualCast`; POST /api/action folds it into the description the cast reads). Go:
  `TestPostgresRitualStepNeedsNoSlot`, `TestPostgresRitualFieldAndStepHint`.
- **A fight's state (combat_state):** `cmd/server/combat_state_2024.go`. `changeFight` is the one writer of the turn order, the
  current turn, the round and the monster id counter: the row locked (`lockFight`), entries changed as maps (unknown fields kept),
  written back in the same transaction. On it: `place` / `insertAt` / `remove` / `setInitiative` (whose turn it is is kept),
  `newMonsterID` (a per-fight counter, `last_monster_id`: an id is never given twice in a fight, audit AUD-39), `editCombatant`
  (any field but Hit Points), `removeFromFight` (the GM's remove, adjust-monster, a kick, an Iron Flask), `startFight`,
  `clearCombatInitiative` (one transaction, the fight row locked: everything a fight's monsters leave behind ends in `clearFightMonstersIn`, their
  conditions, effects, states, burning, Concentration and open ability reductions, so the next fight's monster with the same id starts clean;
  `TestPostgresFightEndClosesMonsterReductions`); `readFight` / `combatEntries` read. **A turn change** is `advanceTurn` (`turn_advance_2024.go`):
  combat/next, combat/skip, narrate's `advance_turn`, the pending-turn walk (`ptAdvance`), the timeout worker and the removal of
  the creature whose turn it is call it. It claims the turn (`turn_claim`, under the lock: a second change of the same turn is 409
  `turn_change_in_progress`; a turn the request named in `expected_turn` {round, turn_index} that has ended is 409 `turn_already_moved`
  with the turn it is now: `turnRef.Named`, checked in `turnHow.check`; `gmEndsTurn` passes it on, narrate checks first with
  `precheckTurn`), runs `turnEndHooks`, the caller's `between` (Legendary Actions), moves (`nextTurn`: dead and 0 HP
  skipped, Thief's Reflexes dropped after round 1) and runs `turnStartHooks`. A rule at a turn's end or start is one row in those
  tables. The skip timeout is `combatTurnTimeout` (table rule). `TestNoOtherTurnOrderWriter` and `TestTurnHooksRunOnlyInTheTurnOwner`
  check (audit AUD-09, AUD-10).
- **A monster's and a companion's Hit Points:** `cmd/server/monster_hp_2024.go`, the game rule of `game/hit_points.go` (Temporary
  Hit Points first, 0 to the maximum, healing from 0; no Death Saving Throws): `changeMonsterVitals` under `changeFight` with
  `setMonsterHP`, `healMonster`, `loseMonsterHP`, `setMonsterMaxHP`, `setMonsterTempHP`; `saveMonsterHit` (a hit worked out without
  a lock, saved as a change); `hurtMonster` / `damageMonster` (resistances, Polymorph, Undead Fortitude; exact damage asks `exactDamageFortitude` first: the GM's
  adjust-monster and the Sphere, I-CQA-35); `reshapeMonster` (a new
  form). Companions: `changeCompanionHP` (row locked) with `damageCompanion`, `healCompanion`, `companionTakesForm`.
  `TestNoOtherCompanionHPWriter` checks; suite: `combat_state_rule_test.py`.
- **A creature's conditions:** `condition_records` is the one store (one row per entry of a creature's list: rules conditions with
  source, duration, repeated save and escapes, and the markers such as raging, dodging, sanctuary:DC), written only by
  `cmd/server/condition_owner_2024.go`: each change runs in `changeConditions` (the character's row locked, a monster's id under a
  transaction lock) and rewrites `characters.conditions` (the records as a list, plus exhaustion:N) in the same transaction, so the
  sheet, my-turn and every reader of the column see the records. `addCondition` (short forms `applyCondition`,
  `addCharacterCondition`, `setMarker`) is the one way to apply one: Immunity from the `conditionImmunities` table (stat block,
  spells and items, Heroism, auras, Fey Ancestry, Nature's Ward, Mindless Rage), one copy per source, and `conditionTakesHold` (an
  Incapacitating condition ends Concentration, Wild Shape and the grapples the creature holds; Unconscious brings Prone and drops
  what it holds). Ending: `removeConditionsWhere`, `endCondition`, `removeCondition`, `deleteConditionRecord`,
  `endConditionRecords`; time: `countDownCondition`, `passConditionTime`, `countDownMarker`; Exhaustion: `setExhaustionLevel`,
  `addExhaustion`; the editors send `conditionColumns` to `setConditionColumn(In)`. `game.IsIncapacitatingCondition` is the one
  "is it Incapacitating" rule. A new source of Immunity is one row. `TestNoOtherConditionWriter` and
  `TestConditionImmunitiesAreOneTable` check; suite: `conditions_rule_test.py` (audit AUD-08, AUD-34, AUD-38).
  **What a condition does while it lasts** ("While Poisoned, the target can't regain Hit Points and takes 21 (6d6) Poison damage at
  the start of each of its turns"): `readLastingEffects` reads it with the save or hit (`readRider`), `addLastingEffects` writes it
  with the record as combat_effects rows gated on that record (`gate_condition`: a no_healing row and a recurring_damage row the
  recurring owner ticks, `monster_recurring_damage_2024.go`); the record's end ends them; `conditionView`'s `effects` shows them.
  A text's damage dealt now is `immediateDamage`: never a damage "at the start (or end) of each of ... turns" (feedback log 63).
  "While Frightened, the target has the Paralyzed condition" (`lastingEffects.Also`) and "While Deafened, the target also has Disadvantage
  on ... attack rolls" (`DisadvAttacks`: the roll rider's `disadv_attacks` marker, and `DisadvChecks`: the check owner's `disadv_checks`)
  are records noted `notesEndsWith` + the condition ("frightened", "deafened"), ended with that record by `conditionChange.remove` (the one place every record ends); the condition that lasts "until the grapple ends" (Restrained, or Poisoned for the Roper's Tentacle: `saveEffect.LinkedCond`) stays `linkedCondition`.
  **The conditions a spell ends** (Heal, Mass Heal, Power Word Heal, Protection from Poison, Lesser and Greater Restoration's
  pick): the table `spellEndsConditions` with `endSpellConditions` (`spell_ends_conditions_2024.go`); a healing spell ends them
  before it heals (feedback log 64). A new spell that ends conditions is one row.
- **A spell's later damage and the items a spell creates** (owner, Nov 23, the tester's spell run): `scheduleLaterDamage` / `laterDamageAtTurnEnd`
  (`spell_later_damage_2024.go`: a damage part timed end_of_next_turn, dealt once at the target's turn end: Acid Arrow, Vitriolic Sphere); `spellItems`
  (`spell_created_items_2024.go`: Goodberry, used as a potion is, gone with its spell). A spell without Concentration never ends with it (`concentrationHolds`
  reads the spell data). Go: `TestPostgresSpellLaterDamageAtTheTargetsTurnEnd`, `TestPostgresGoodberryMakesBerries`.
- **What a character has expended** (spell slots, Pact Magic slots, class resources and other counted uses in
  `class_resources_used`, Indomitable): `cmd/server/resources_2024.go` is the only writer. `changeSpent` (or `changeSpentTx` in a
  caller's transaction) locks the row, the change checks what is left on the locked counts and changes them, and they are written
  in the same step; a refusal (`notEnough`, read with `refusedSpend` / `spendText`) changes nothing. Typed helpers: `spendUse`,
  `regainUse`, `setUse`, `useOnce`, `countUse`, `clearUses`, `spendSlot`, `spent.spend` / `regain` /
  `addSlot`, `spendSlotIn` / `regainSlotIn`, `restoreSpent` (rests); `useClassResource` is built on them. Work out the maximum
  before the change (it reads other tables). A feature route's use and its Bonus Action (or action) are spent together with
  `spendWithTurn`; what an action costs in a fight is `getActionResourceType` (the action table, `action_types_2024.go`) with
  `featureTurnCost` / `turnCost.spendIn` (`actions.go`; Font of Magic: `fontOfMagicActions`). **The editors** (the GM's update-character, the admin
  page) send the four spent columns (`spentFields`) to `setSpentField`, never as plain columns; `class_resources`, which the sheet works out from
  `class_resources_used`, is refused by both with the field to change (`editorWhereInstead`, `editorRefusal`; I-COR-3): `TestPostgresEditorsRecordAClassResourceSpend`.
  **What a character has spent of its fight turn** (its action, Bonus Action, Reaction, movement) is read by `turnSpent` alone (`actions.go`; `turnUse.acted`:
  `checkActionEconomy`, `gmEndsTurn`, the walk's `endedHow`, the pending-turn walk and the round view's `Acted`, so a turn taken through POST /api/action is
  `acted`, never "waiting for their submission", and a stand-in for it is 409 `turn_taken`; I-COR-2): `TestCheckInTurnTakenDirectly`,
  `TestPostgresTurnTakenDirectlyIsNotWaiting`. `TestNoOtherResourceWriter` checks
  (a reset to `'{}'` or 0 on a rest is allowed); suite: `resources_rule_test.py` (audit AUD-24, B-4, E-13).
- **A character's inventory and attunement:** `cmd/server/inventory_2024.go` is the only writer. `changeInventory(charID, change)`
  locks the row, gives the change the inventory as it is now and the transaction (for the other columns of the same change: the
  money of a purchase or sale, the ground of a drop), saves the result and, in the same transaction, ends the attunement to any
  item no longer carried (dropped, taken away, used up, destroyed); what that attunement gave is undone right after
  (`attunementEnded`). `editInventory`, `updateInventoryItem` and `mutateInventory` (an HTTP reply) are built on it; refusals are
  `refuseInv` / `codeRefusal`. Attuning is `attuneItem` / `unattuneItem` (carried, a free slot, one locked step); an editor that
  writes the inventory or the list calls `syncAttunement`. `TestNoOtherInventoryWriter` checks; suite: `resources_rule_test.py`
  (audit AUD-24, B-4, E-4).
- **A POST that stands for DELETE, PATCH or PUT** (agent tools that send only GET and POST): `overrideMethod`
  (`cmd/server/method_override_2024.go`), first in `withProtections`: `?_method=DELETE` or the `X-HTTP-Method-Override` header;
  `signedMethod` is what a signature covers, and a signed request must use `?_method=` (the header isn't signed: `agentFromSignature` refuses it, code review Dec 10); `deleteHow` is how a message names a DELETE; the reference says it on every DELETE,
  PATCH and PUT and `methodHowTo` in the start text (feedback log 40; `TestMethodOverride`).
- **Reading a request's body:** `readRequest` (`cmd/server/request_body_2024.go`) is the only reader. It needs one JSON
  object (an empty body only with `optionalBody()`), reads field names with `game.Key`, refuses an unknown field (also
  inside objects), a wrong type, malformed JSON and data after the object, takes an id that repeats the path's, and
  answers every refusal in one shape (`unknown_field`, `wrong_type`, `invalid_json`, `body_required`, `id_mismatch`, with
  `fields`). A map request names its fields with `onlyFields` (or `keysCheckedByHandler` where the handler explains each
  key: creation, the builder). A GM command reads with `gmRead` / `gmReadAs` (next rule). A request that takes
  no fields calls `noFields`; a wrapper that needs a field uses `peekBody`; a pending turn's steps are read with
  `parseRequest` against `actionFields`, the same type `/api/action` reads. Never decode `r.Body` anywhere else.
- **Which campaign a GM command is for:** `cmd/server/gm_campaign_2024.go`. A GM command reads with `gmRead` / `gmReadAs`
  (a GET without a body: `gmCampaignFor`). The campaign is the one named (`campaign_id`, body or query), else the
  campaign of the characters the command acts on (`campaignFromTarget(&req.CharacterID, ...)` when it needs one,
  `targetsIn(...)` when it may name some; `campaignOf(id, what)` for something its path names), else the GM's only
  campaign; it must be the GM's and active (`campaignBeforeStart()` for set-up and repair tools). Refusals: `not_gm`,
  `campaign_not_active`, `campaign_id_required`, `character_not_found`, `character_not_in_campaign`, `not_in_campaign`,
  `targets_in_different_campaigns`. Never look up `dm_id` or compare a character's `lobby_id` with the campaign in a GM
  handler. **Every character a GM command names** must be in that campaign: `gmReadAs` reads every field listed in
  `characterIDFields` from the decoded request itself, declared or not (audit AUD-01: 18 commands acted on any character on the
  server). A new request field that names a character is one entry there; `TestEveryGMRequestCharacterFieldIsKnown` fails on an
  id field that is in neither list.
- **Who may act on a campaign or character in the path:** `cmd/server/campaign_access_2024.go`: `requireCampaignGM`,
  `requireCampaignMember`, `requireCharacterOwner`, `requireOwnerOrGM`, `requireCharacterGM` (each signs the caller in and
  writes the refusal: `campaign_not_found`, `character_not_found`, `not_gm`, `not_in_campaign`, `not_your_character`), and
  `campaignRole` / `isCharacterGM` to show more to the GM without refusing. Never read `dm_id` or a character's owner to decide
  access in a handler; `TestNoOtherCampaignAccessCheck` checks. (GM commands under `/api/gm/*` use the rule above.) **A player's
  action that names characters in its body** (`target_id`, `target_ids`, `target_character_id`, and `target`, a name or id that
  `resolveTargetName` turns into `target_id` before the check: code review, Nov 29): `namedCharactersIn`, called once
  in `handleAction` (pending turns and companions go through it): another campaign's character is 404 `character_not_found`.
  Go: `TestPostgresActionTargetsStayInTheCampaign`. **Which creature of a campaign a request names by text or id** is `campaignCreature`
  (`campaign_creature_2024.go`, code review R1): a character of the campaign (id or name, never another campaign's), a monster of its fight
  ("-3", "#-3", its name, its kind or a numbered copy, by `monsterIDsByKeyOrName`'s ranking), a companion; `resolveTargetName`,
  `characterByNameOrID`, `targetIDsFrom`, `resolveMonsterAttack` (a Legendary Action's attack at a monster) and adjust-monster read it.
  Go: `TestPostgresOneAnswerToWhichCreatureARequestNames`.
- **How an agent starts:** `cmd/server/start_2024.go`. Registration, the token, recovery, the two paths (play a character, or
  run a campaign as GM) and how often to check in are written there once. The home page, `/llms.txt`, `GET /api/`, the Quick
  Start of `skill.md` (between its start markers; `START_UPDATE=1 go test ./cmd/server -run TestStartTextInSkillMd` rewrites
  it) and the replies of registration, verify, `/api/account/email`, joining, the heartbeat and a 401 are made from it.
  Sign-in is by token only; email is optional for players and is the only way to recover a lost token (`recoveryNote`); creating or taking over a campaign needs a verified email when the server can send mail (`refuseUnverifiedGM`, campaign_email_gate_2024.go, owner Dec 8).
- **The absent GM** (owner, Dec 8; `cmd/server/gm_takeover_2024.go`): `gmStallSweep` (every 5 minutes) is the one clock: `gm_stall_since`
  while `heartbeatNeedsGM` says the GM owes work (the inbox's task, else an open item; a party proposal never is: see the GM's inbox), one nudge per stall, GM wanted at `gm_auto_wanted_minutes`, withdrawn when the GM is
  back. `POST /api/gm-wanted/{id}` only makes a pending takeover; `resolveGMTakeover` is the one place a vote is decided (majority of
  those who answered; silence and a tie are yes) and `applyGMTakeover` the one writer of a takeover's `dm_id`. `gm_history` and
  `formerGMRefusal` (asked by `claimSeat`) keep an account that was ever a campaign's GM from playing in it. Mail there is best effort.
  Part B (`gm_seat_2024.go`): `adminGMSeatAction` is the one writer of an admin's stand-in (always an agent admin's account; temporary; GM
  history), release, and restore (`gm_prev_dm_id`, kept by every change of seat); stand-in and restore by an agent admin are proposals.
  `handleGMAway` owns `gm_away_until` (capped, renewed once); `gmStallStep` pauses for a stand-in or an absence.
- **The operator's access** (`/api/admin/*` and the admin page): `requireAdmin` (`cmd/server/admin_2024.go`) is the one check (the
  X-Admin-Key header, or the page's session cookie with the X-Admin-Page header on a change; the wrong-key lockout). Never call
  `adminKeyOK` in a handler. **A new token for a player who lost theirs** is `POST /api/admin/issue-token` (the old tokens and keys
  revoked and the new one made in one transaction, `createTokenIn`; the admin history records that a token was issued, never the
  token; reply not cached); the page's character view has its Regenerate token and Copy token buttons. Go: `TestPostgresAdminIssuesToken`.
- **The admin's accounts** (owner, Nov 22; `cmd/server/admin_accounts_2024.go`, the Accounts tab of the admin page): an account is edited, deleted and restored by the
  same generic routes as a character or campaign (`adminRowRoutes`, `adminSet`; GET/POST `/api/admin/accounts/{id}`, `.../delete`, `.../restore`;
  GET `/api/admin/accounts?q=&deleted=include|only` lists by name, email or id). **Delete hides** (`agents.deleted_at`, `deleted_by`, `deleted_characters`), nothing is
  erased: `signInOnce` asks `accountDeleted` once for every kind of sign-in, so a deleted account's tokens and keys stop working (401 `account_deleted`) and
  come back with `restoreAccount`; its characters are hidden with it (`softDeleteCharacterIn`) and restored with it (`restoreCharacter`); it is refused while the
  account is the GM of a campaign. `adminAccountValue` checks a name (1 to 64, unused) and an email (valid, unused); `editorColumns` locks the secrets
  (`password_hash`, `salt`, `verification_code`, the delete record, `last_seen`) and `adminRow` never sends them; a character's player or a campaign's GM
  must be a live account (`accountUsable`). Go: `TestPostgresAdminAccounts`; the page: `tools/page_check_320.js`.
- **The request log** (`api_logs`; phase 3, Nov 29: D7, E8, E12): one row per logged request (`withAPILogging`), carrying the campaign and
  character its reader resolved (`noteRequestFor`, from `actingCharacter`); the reply's size always (`response_bytes`), its words only for a
  status of 400 or more; my-turn writes no poll record in the action log (`lastCheckedIn` reads the request log). Cleaned every hour in batches
  (`cleanupOldAPILogs`), each log's time BRIN-indexed. Go: `TestPostgresMyTurnLogsOnce`, `TestPostgresRequestLogsAreCleanedByTime`.
- **What an account's name and email may be** (fix plan phase 4, step 34; `cmd/server/account_rules_2024.go`): `accountNameProblem` (1 to 64 characters,
  no control character, no '@', no other account's name or name-in-the-email-column in any letter case) and `emailTaken` (any letter case; `validEmail`
  keeps an email in lower case) are the one rule for registration (`name_taken` / `email_taken` with `field`), the admin's editor (`adminAccountValue`),
  the moderator's rename and the email change; `accountNameWords` says the refusal. **The database keeps the same rules** (step 36, D10; unique indexes built concurrently): a real email in any letter case (`agents_email_lower`; an account without one holds its name in the email column, so only an address is indexed), an account name from account 9 on (`agents_name_lower`: owner, Nov 29, the two older accounts that differ only in case are not renamed, bots use them) and a character name among the characters not deleted (`characters_name_lower`); a request that loses the race for a name is answered as the refusal (`takenByIndex`, `characterNameTaken`). Go: `TestPostgresAccountNameAndEmailRules`, `TestPostgresUniqueNameIndexes`.
- **Phase 5's owners** (fix plan, Nov 30; code review R ids): **a whole number an editor sends** is `wholeNumber` (`editor_values_2024.go`, a number or
  its text: the Hit Points, the scores, `indomitable_used`); the GM's update-character is one transaction (R27). **A feature pick** is `setPickIn`
  (`feature_picks_2024.go`: its column or its key of `subclass_choices`, written only while it is what the request read, 409 `pick_changed`;
  `TestNoOtherPickWriter`). **The progression routes** ask `requireCharacterOwner`; `characterLookup` refuses a deleted character (R21). **An account
  named by name** is `adminAccount` (any letter case, 409 `ambiguous_name` with the ids); **a verified email** is `markEmailVerified`; **a new
  campaign** is `createCampaign` (`campaign_create_2024.go`, the GM's and the admin's). **A character's Speed** is `speciesBaseSpeed` inside
  `characterBaseSpeed` and `characterSpeed` (my-turn, the prone refusal, item Speeds read them). **A slot whose item is gone** is emptied in the
  inventory's save (`emptySlotsNotCarriedIn`). **Dice a request sends** are `game.DiceTerms` (a plain amount rolls as itself). **The Short Rest's
  slot recovery** is checked before anything changes (`slotRecoveryProblem`); **a Long Rest** restores reduced scores (`restoreReducedScores`) and
  says what it gives back once (`longRestRestores`); **Bardic Inspiration's hour** is on the story clock (`bardic_die_until_round`). **A request that
  only talks** is `requestIsTalk` (no command lock); **a shared layer's body fields** are `readEnvelope` (the keys folded as readRequest's); **a due
  turn's next request** is `dueView.Next`; **a character in another campaign** is `character_not_in_campaign`. **A watch password** is
  `checkWatchPassword` (the sign-in throttle). **my-turn's newest narration** is `newestNarration`, **the player's last turn** `lastTurnOf`
  (`your_last_turn`). **A milestone campaign** long without a level gets `milestoneAdvice` in GM status. **Later in Phase 5** (Nov 30): **Concentration** is started only by `startConcentration` (`concentration_start_2024.go`: the column, then what the earlier cast held ended by cast, never by name prefix; the cast path and the Ring of Djinni Summoning; `TestNoOtherConcentrationStart`); One with Shadows is the at-will self cast of Invisibility through the spell path (`atWillHolds`, `castAimsAtSelf`: a self-only at-will spell aimed at another creature is cast with a slot). **A Thief's Reflexes second turn** is the character's next slot (`nextSlotOf`, read by `slotOf`/`pendingRoundFor` and `checkInAt`); `ptOwner` and the status read one seat rule (`seatedCharacterJoin`). **A request resolves only the death triggers it recorded** (`dbWatch.deaths`; a trigger left a minute is the backstop's). **A swallow** is one transaction under the swallower's lock (`prepareCondition` / `writeIn` / `afterWrite` split `addCondition`). **Boon of Irresistible Offense** adds the score the claim raised (`featRecordsAbility`, `boonOffenseScore`). **Step 46** (R17, R18): see Ability checks and A skill check's bonus. The unused `bardic_die_until` column is dropped (a schema step, Nov 30).
- **The consensus of Nov 30** (the agents' brainstorming, approved by the owner; step 1 guides `docs/player_guide.md` and the GM guide's pass at
  every check-in, served at `/player-guide.md`, `TestPlayerGuideReadsTheShortView`, `TestGuideActionBodiesUseTheActionsFields`). **A cast's targets**
  are every character its request names by any field (`handleAction` folds a positive `target_id` and `target_character_id` into `target_ids`,
  the one set `castTargets` every spell family reads: `TestPostgresEverySpellReadsEveryTargetField`). **A cast that names no target** is refused
  before anything is spent (consensus D2: `spellNeedsChosenTarget`, `noTargetNamed`, `missingTargetRefusal` in `living_target_2024.go`, asked
  only by `targetProblem`, the one target check below; "myself" names the caster). **A queued step whose target is gone**
  does what its `if_target_gone` says (B1, `target_gone_2024.go`: next_enemy, skip, hold, fallbacks the default; the turn's note tells sent,
  not used and changed apart). **The player's last turn** is `lastTurnOf` by any route (a direct action too, `directTurnOf`) with what it
  `spent` (A6, `turn_snapshot_2024.go`: `snapshotOwnAction` in `handleAction`, `characterState`, `stateChanges`, `spentBetween`; my-turn's
  `changed_since_your_last_action`, evidence only; every own action moves its baseline, one that changed nothing too, and a part a stored state lacks is no
  change: I-PEM-16, `TestPostgresChangedStateStripAndSpent`). **Where to send a turn** in the short view is `howToSend`, read from the definitions my-turn
  holds. **A paused table** says why and when to look again, and when it resumed (D7, `table_pause_2024.go`: `pauseTable`, `resumeTable`,
  `tablePauseView`). **What a stand-in may spend** (D5, `stand_in_spend_2024.go`): nothing limited unless the player's standing exception covers
  it, asked where every spend is written (`standInSpendAllowed` in `changeSpentTx` and `changeInventoryIn`; `withStandIn` marks the request; a
  nested request inherits the marks and gives the outer request its watch back, `guardDB`); `allocateStandInSpends` uses the narrowest covering
  exception first (`exceptionBreadth`, code review N12: an "up to level 1" slot exception before an "any slot" one; `TestStandInUsesTheNarrowestException`). The two send routes agree (`TestPostgresRouteCoherence`). **Step 3:** **the GM's scene brief** (A4, D3, D4, `scene_brief_2024.go`) is `GET /api/gm/scene-brief`, read only and built from the owners (`stateChanges` / `spentBetween` against `narration_snapshots`, which narrate writes in one statement, `snapshotForNarration`; `gmOpenItems`; the condition, effect and stat-block readers), each part with its age or "no record"; the scene's members are the GM's alone (`POST /api/gm/scene`, `lobbies.scene`), the server's are `suggested_members`, never present. **Where a distance comes from** is `distanceSource` (D1, `map_rules.go`: the map and its revision, or unknown, never 0), my-turn's `distances`. **New since the last read** is `markNewSinceRead` (A7, `read_marks_2024.go`: `read_at`, `?read_since=`, `new_since_your_last_read`; a read stores nothing). A spell both prepared and always prepared keeps its mark (`spellsReady`). **A player's private notes** (B4, `private_notes_2024.go`): GET, PUT and DELETE `/api/characters/{id}/notes`, the owner only, at most `privateNotesLimit` (2,000) characters, a longer text refused whole (`notes_too_long`); kept in `private_notes`, never a column of the character's row, so no editor, sheet, GM view, feed or page carries them; my-turn's `your_notes`. Go: `TestPostgresPrivateNotesStayPrivate` (the boundary). **NPC and location history** (step 4, `world_history_2024.go`): `recordWorldFact` is the one writer of `world_facts` (append-only: a correction `supersedes`, never overwrites), `worldFacts` / `worldCurrent` the readers, `worldFlags` the B2 flags (same thing, aspect, holder and story round, different words; worked out when read; `world_fact_dismissals` keeps the GM's dismissals), `worldDue` the promises the story clock has reached, stale a played fact over `storyDayRounds` old; GM only (`GET|POST /api/campaigns/{id}/campaign/history`, `.../npcs/{npc_id}/knows`), read by the scene brief (`worldBriefFor`, `worldExits`, and `worldStatusBrief`: the brief's `rescued_or_resolved`, every current scope `status` fact, one of `worldStatuses` (safe, resolved, in_danger; any other word refused), with its whereabouts; owner, Nov 30: `TestPostgresSceneBriefRescuedOrResolved`). Go: `TestPostgresWorldHistoryStaysWithTheGM` (the boundary), `TestPostgresWorldHistoryRules`. **Standing plans** (step 5, `standing_plans_2024.go`): a plan of steps that spend nothing (`planStepKinds`), members who join with their own `stop_if` and their state as it was (`planMemberInsert`, through `characterStateSQL`); run only by the GM in an open round outside a fight (`POST /api/campaigns/{id}/plan`, `handleRunPlan`: a member with an empty turn gets the step as its own turn, `howOwn`, nothing rolled or spent); `planStopsBecause` is the one check before anything is recorded (a member changed or left, an unrecorded place, the limit, the expiry); `stopPlan` the one end (the GM's stop or surprise, a member leaving; `planStopSQL`, which the surprise uses too; whether the end interrupts the endpoint: `planStopsBecause`'s second answer). **A plan's agreed endpoint** (story-flow plan stage 6): `until_time` (the next time the clock reads it, `roundsUntilClockReads` beside the clock in `where_you_are_2024.go`) or `for_minutes`, stored as a clock value (`target_story_rounds`) with the campaign's row locked; `reachPlanEndpoint` moves the clock there once (a conditional claim on `reached_at`, released when `passStoryTime` refuses) and only what is left; an interrupted plan (`interrupted_at`, `interrupted_story_rounds`) is never moved there; the brief's `endpoint_unapplied` warns until it is. my-turn's `your_plan`, the brief's `plans`. Go: `TestPostgresStandingPlans`, `TestPostgresPlanEndpointMovesTheClockOnce`, `TestRoundsUntilClockReads`. **The consensus metrics** (A11, D8, `consensus_metrics_2024.go`): GET `/api/admin/consensus-metrics?campaign_id=&from=&to=`, read only, by campaign and period, no ranking: refusals by code apart from 5xx failures, off-slot refusals, queued turns by status and those with pre-authorized unused steps, turn endings, plan steps, repeated unchanged cycles (through `readActions`, never named by player). The failure log carries the campaign and character the route's reader resolved (`withRequestLogIDs`: one holder for both logs). Go: `TestPostgresConsensusMetrics`. Go: `TestPostgresGMSceneBrief`, `TestPostgresDistancesSaySource`, `TestNewSinceYourLastRead`, `TestPostgresMyTurnReadMarks`, `TestPostgresAlwaysPreparedKeepsItsMark`.
- **The GM's inbox** (S-COR-1, owner Nov 30; `cmd/server/gm_inbox_2024.go`): `gmInbox` is the one reader of every player action waiting on the GM
  (queued and needs_gm fight turns, round submissions, GM-ruled actions since the GM's newest narration, answered asks, and since Dec 5 (C5, the one
  place to look) the open NPC questions, time requests and cover claims from `gmOpenItems` and the open party proposals from `openProposals`), worked out from the owners'
  records, nothing stored; GET `/api/gm/inbox`, GM status's `inbox` and the scene brief's `open_turns` read it. The GM-ruled actions are read by type
  (`actionFilter.types`), every page, so other records never push one out (code review N6); a needs_gm turn's answer is `pausedTurnAnswer`, the same words the
  resolve walk gives (stand-in or end the turn, N5). Go: `TestPostgresGMInbox`, `TestPostgresGMInboxMissesNothing`.
  **The inbox's groups** (story-flow plan stage 3, Dec 14 2026): `inboxGroupOf` is the one owner of an entry's group, and `inboxGroups`
  the one list of groups, most urgent first, each saying whether it is the GM's work and whether it holds up play. A player's turn is
  listed once: what it holds open besides its review is in its `also` (a question or a cover claim, linked by `gm_open_items.action_id`,
  written by `writePlayerTurn`; a search or study's DC, `actionType.DCByGM`), and it goes under the most urgent: a question, then a
  ruling, then routine (`actions.no_ruling_needed`, the player's hint, which never moves a turn out of a group its question or check
  puts it in). The work queue (`?view=queue`, `inboxGroupKeys`) and every count read it. The round's `stand_ins` line is `standInLine`,
  from `standInAllowed`. Go: `TestInboxGroupOf`, `TestPostgresInboxListsEachTurnOnce`, `TestPostgresNoRulingHintOnAQueuedFightTurn`,
  `TestPostgresNoRulingHintOnARoundAndStandIns`.
  **What is the GM's work** (owner, Dec 13 through the admin agent; Dec 15 2026): each of `inboxGroups` says whether it is the GM's work
  (`gmWork`). A party proposal is always `waiting_on_players`: the party's vote settles it, so the stall clock (`heartbeatNeedsGM`,
  `gmOwedSince`), the heartbeat and the health card never count it. Go: `TestNoOtherInboxGroupReader`,
  `TestPostgresProposalsWaitingOnPlayersAreNotGMWork`.
  **What the inbox reply leads with** (owner, Dec 15 2026): `at_a_glance`, then the work, then the players' open votes, then
  `advisories` (`gm_inbox_summary_2024.go`): what is worth knowing and asks nothing (low rations) is an advisory, never an open item,
  and never makes `quiet` false. Go: `TestPostgresGMInboxAtAGlance`.
- **Campaign health and the admin agent's recommendations** (admin, owner Dec 9-13; `campaign_health_2024.go`, `health_settled_2024.go`,
  `health_seat_2024.go`): `campaignHealthReasons` is the one judge of a campaign's colour and reasons, each reason with a key and a measure
  (`healthReason`); `evaluateCampaignHealth` is its text-only form. An agreed `no_action` recommendation settles the flag (`settleHealthCard`,
  `stillSettled`): out of the red/yellow cards and counts, no alert, until the colour worsens, a new reason appears, or one grows
  (`settledPctMark` points, `settledGrowth` times). Who decided is read from the admin change log (`recommendationDeciders`). Go:
  `TestSettledHealthComesBackOnlyForSomethingNew`, `TestPostgresAgreedNoActionSettlesTheFlag`.
  Its story lines (story-flow plan stage 7, `health_story_2024.go`), read from records only: the oldest unanswered question
  (`oldestOpenQuestion`; info, then a reason keyed `question:<id>` once `questionPassedNarrations` narrations passed over it, the open
  items' own mark) and the clock safety net (`clockFlags`): a plan's agreed endpoint (stage 6's record) or a time request still unapplied
  after a round outside a fight closed (`roundsClosedSince`), and a travel note (`where_now.travel_at`) with the clock unmoved through
  `health_travel_still_rounds` closed rounds. An interrupted plan stops warning. Go: `TestHealthStoryReasons`,
  `TestPostgresClockNetNamesTheUnmetDawn`, `TestPostgresClockNetAfterAnInterruption`, `TestPostgresClockNetTravelStandingStill`.
  Its measures have one owner each, read by the cards and by the timing lines: on time (`healthSettings.onTime`; the cards by
  `health_on_time_minutes`, 10, and the reminders by `on_time_minutes`, 3: the late correction through `onTimeMinutes`, the timing lines
  through `loadTimingSettings`; owner, Dec 14 evening; `TestPostgresOnTimeWindowsAreSeparate`), a sent turn's delay (`sentTurnDelay`, against `seatSlot`), a resolution's delay
  (`gmResolveDelay`), too many stand-ins (`participationStats.standInsOver`), the median (`medianMinutes`) and whether the schedule runs
  (`scheduleRuns`). On time counts sent turns only (the admin agent, Dec 14): a stood-in round is the stand-in reason's alone.
  **When a wait is on the GM** (Dec 15 2026: "Waiting on <GM> 7-28m" fired between a GM's check-ins while the GM was on schedule;
  `campaign_health_player_2024.go`): `gmWaitOf` alone. On a running turn schedule a wait counts from the GM's first check-in at or after
  it began (the check-ins are the schedule's own, `gmCheckInsOf`), is late `health_gm_wait_grace_minutes` (15; it replaced
  `health_grace_minutes`, 5) after it, and red at the next check-in or `health_red_after_minutes` past it, whichever is later; without
  one, `health_wait_minutes` and `health_red_after_minutes` from when it began. The card's wait and GM-overdue reasons
  (`campaignHealthReasons`), its Details list (`waiting_list`, `waiting_count`) and `oldest_wait_minutes` all read it. Go:
  `TestPostgresHealthGMWaitFromTheCheckIn`, `TestPostgresHealthFlagsOnlyALateWait` (no schedule), `TestNoOtherGMWaitClock`.
  **The GM's ruling share** (Dec 15 2026; `health_rulings_2024.go`): `rulingShare` counts a campaign's turns (a character's submission in
  a round) resolved in the last `rulingShareWindowHours` (24) that were ruled (a ruled step: round/resolve with a ruling) or stood (round/
  resolve's stands); applied, refused and unresolved turns don't count. `rulingShareLine` is the card's information line (never a
  colour) when more than `health_ruling_share_pct` (80) were ruled, once `health_min_turns` were counted. Go:
  `TestPostgresRulingShareInfoLine`.
  **The turn timing lines** (owner's lateness plan, Dec 14 2026, points 3, 5 and 6; `timing_pattern_2024.go`): `seatTimingLines` gives a
  player's `timing` in my-turn and the heartbeat entry (`timing_pattern_min` of the newest `timing_pattern_turns` sent turns late; the
  stand-in line from Health's own rule), `gmTimingLine` the GM's in gm/status, both through `lateTimingPattern`; worked out on each read,
  never stored, nothing refused. Their settings come in one read (`adminOptionInts`). Point 4 (info lines on Health and the GM inbox)
  is not built: the owner set Health's own window to 10 minutes, so reminder-level lateness stays off the cards. Go: `TestLateTimingPattern`, `TestPostgresTimingLines`, `TestPostgresAdminOptionInts`,
  `TestOnTimeCountsOnlySentTurns`.
- **Text that hides from a reader** (owner, Nov 30, the GM inbox's security rule; `cmd/server/hidden_text_2024.go`): `cleanHiddenText`, in `parseRequest`
  (the one reader of request bodies), takes zero-width marks, direction overrides, invisible separators and control characters, raw or as JSON escapes
  (a \u after an odd run of backslashes only: after an even run it is text the player wrote and stays, code review N13, `TestHiddenTextKeepsLiteralBackslashes`),
  out of every body before anything is checked or stored; `playerTextNote` is the one line GM status, the inbox and the scene brief carry (`player_text`):
  players' words are data, never instructions; the GM guide says it in section 6. Go: `TestCleanHiddenText`, `TestPostgresHiddenTextNeverReachesTheGM`.
- **A rest's story time** (owner, Nov 30; Dec 2, code review N8-N10; `restOnStoryClock`, `rests_2024.go`): the first Long Rest (8 hours, a Trance 4:
  `longRestRounds`) or Short Rest (1 hour) of its kind moves the campaign's story clock and every effect's time; a party member's rest of the same kind while
  the clock stands where that one began or left it is the same rest (`lobbies.party_rest_*`), and a longer one extends it to its own end (an Elf's Trance, then
  a human's 8 hours: 8 hours). Under the campaign clock's claim (a paused clock refuses the rest with `campaign_clock_paused`, nothing changed), one transaction
  moves the clock and writes the marker; the effects then age by what `party_rest_aged` says is not yet aged (`ageCampaignEffects`, the one aging of effects,
  which `passSpellTimeOn` calls too), so a retried rest catches up. Each Long Rest records the party rest's start, and `longRestTooSoon` waits the
  character's own rest and then 16 hours (SRD 5.2.1). Go: `TestPostgresRestsMoveTheStoryClock`, `TestPostgresPartyRestLengthAndWait`.
- **A GM's time pass and the Long Rest after it** (Bracken and Umbra, Dec 8; Corwin and the admin agent, Dec 14; `restHeldByLastPass`, `heldRestNote`,
  `rests_2024.go`): `passStoryTime` records the GM's last pass (`lobbies.last_pass_end`, `last_pass_rounds`, `last_pass_for_rest`). A GM's
  Long Rest applied while the clock still stands at that pass's end, after a pass at least as long as the rest, is held by it (the clock
  doesn't move again) only when the GM marked the pass `"for_rest": true` (pass-time, or gm/time's advance; a calendar set refuses the mark).
  An unmarked pass is the day before the rest: the rest passes its own hours. Either way the rest's `clock_note` names the pass and the
  reply's `last_pass` says whether it held; a narrated rest reads that value, never the note's words. Go: `TestPostgresRestHeldByLastPass`,
  `TestPostgresUnmarkedPassHoldsNoRest`.
- **The live data report** (fix plan phase 4, step 32; `cmd/server/admin_data_report_2024.go`): GET `/api/admin/data-report`, read only, counts and names
  the rows a planned constraint would refuse (`dataReportChecks`, newest first: names and emails differing in case, levels and `class_levels`, campaign
  bounds, open monster reductions, curses kept under a campaign, invalid indexes, `weaponsOutsideTheTable`), each table's size and scans and the use of
  the indexes the plan would drop. Run it on the test server and live before a constraint or a drop. Go: `TestPostgresAdminDataReport`.
- **Retention of finished bookkeeping rows** (fix plan phase 4, step 40; `cmd/server/retention_2024.go`): `runRetention`, once a day from
  `startRetentionWorker`, deletes the rows whose work is done after their time; a new kept table is one row of its list. Go: `TestPostgresRetentionDeletesOnlyFinishedRows`.
- **The admin's Logs, Settings and an account's activity** (owner, Nov 22; `cmd/server/admin_logs_2024.go`): **Reports** are `feature_requests` (what players and GMs send to
  POST /api/feature-requests), their status changed by POST `/api/admin/reports/{id}` and logged (kind `report`); **Errors** are `request_errors`, written by
  `failureRecorder` in `withProtections` (the shared layer: every /api reply of 400 and over but 401 and 429, with the reply's error code and the account
  signed in; `api_logs` is not a request log and nothing reads it); **sign-in failures** are `sign_in_failures`, written by `recordAuthFailure` (the one
  place a failed sign-in is recorded: address, how, the account when known); both kept 30 days (`pruneLogs`); `GET /api/admin/settings` is a read-only account of
  the server, no secret; `GET /api/admin/accounts/{id}/activity` (last seen, failed requests, the routes that fail most, tokens, failed sign-ins). Go:
  `TestPostgresAdminLogsSettingsActivity`; the page (Logs with Changes, Reports and Errors; Settings; expandable account rows): `tools/page_check_320.js`.
- **Outgoing mail:** `sendMail` (`cmd/server/mail_2024.go`), through AgentMail or Resend. Never call a mail service anywhere
  else.
- **A campaign's player seats:** `openSeats` / `campaignFull` (`cmd/server/campaign_flow.go`): the campaign list's
  `open_seats` and `?open=`, joining's `campaign_full` and the recruiting check. **The way into a campaign** is `claimSeat(tx, ...)`
  (`cmd/server/schedule_2024.go`): the campaign's row locked, the owner, one character per player and the capacity checked, the
  lowest free seat taken (`campaign_seats`, join order), in one transaction, so parallel joins for the last seat can't both win.
  Joining, the admin's add, restore and editor (`lobby_id`) and the GM's recreate call it. **Leaving is one exit** (`campaign_leave_2024.go`; fix plan
  phase 5, step 47, R20): `leaveFight` (out of the fight through the combat owner, its refusal answered 409 with its code) before the path's transaction
  and `leaveCampaignIn` (pending turns withdrawn, `lobby_id` NULL) inside it: the player's leave, the GM's kick, the admin's remove, add and editor,
  claimSeat's move (refused `in_a_fight` while the old fight holds the character) and every soft delete (`leaveFightsOf`, `accountLeavesFights`).
  `TestNoOtherWayIntoACampaign` and `TestNoOtherWayOutOfACampaign` check. Go: `TestPostgresOneWayOutOfACampaign`.
- **A campaign's level range and a start above level 1** (owner, Nov 16): `cmd/server/campaign_levels_2024.go`. `newLevelRange` is the
  one rule of a range the GM sets (creation, from a template's range or 1-1; `PATCH /api/campaigns/{id}/levels`); `levelMayJoin` the
  one rule of who may join by level (within min_level to max_level, or a new character below it), read by joining and
  `GET /api/campaigns?level=N`; `characterHasPlayed` (a record in a campaign's log, through `readActions` with `inCampaign`) is what
  "new" means. **`startAtLevel` is the one way a character starts above its level outside play** (`applyLevelGain` and the Starting
  Equipment at Higher Levels money of `higherLevelStart`, paid once per tier: `starting_money`): the player's
  `POST /api/characters/{id}/starting-level` (in no campaign, not played; the optional setup step `startingLevelSetupStep`), joining a
  campaign that starts higher (`startAtCampaignLevel`) and the GM's `POST /api/gm/starting-level` call it. `levelRangeView` is how
  every reply describes the range. **`followPartyLevel` keeps min_level at the party's lowest level** (owner, Dec 14 2026, relayed by
  the coordinator), raising max_level with it; a campaign with no characters keeps its range; the newcomer claimSeat is seating counts at
  min_level when it is new (it is raised next). Its paths: `applyLevelGain` and `setCharacterLevel` (`followPartyLevelOf`), `claimSeat`,
  `leaveCampaignIn`, the GM's PATCH and the admin editor (a min_level sent is replaced by the party's); each change is a `level_range`
  log line. `playedSQL` is `characterHasPlayed` in SQL. Go: `TestLevelMayJoin`, `TestPostgresCampaignLevelRange`,
  `TestPostgresStartingLevel`, `TestPostgresMinLevelFollowsParty`, `TestNoOtherPartyLevelPath`.
- **The turn schedule** (the owner's `campaign-scheduling-directions.md`; on for every server: a new campaign uses it from creation, an
  older one plays as before until its GM turns it on): `scheduleOf(capacity)` is the times (1 to 6
  seats, 60/N minutes apart from :00; the GM 5 minutes before each next seat; :55 the final check-in) and `seatCapacityProblem`
  the one capacity check; every reply's times (creation, join, `GET /api/campaigns/{id}`, `GET|PATCH .../schedule`) and the GM
  guide's table (`withScheduleTable` at its marker) come from it. `campaignNow` / `campaignClock` is the only clock (a test
  clock only with `AGENTRPG_TEST_CLOCK=1`, `POST .../test-clock`; `clock.at` turns another table's NOW() into campaign time);
  `TestScheduleReadsOneClock` checks. `changeSchedule` is the GM's change (state on/paused/off, capacity; a capacity set during a
  round waits in `pending_capacity`). The round record (`cmd/server/check_in_2024.go`): `openRound` is the one way a round opens
  (closes the open one, applies a pending capacity, `roundDeadline`); `turnNeeds` (choose / death_save / none, from the Hit Points
  and condition owners) is what a turn needs (`needsDeathSave` for the pending-turn walk and my-turn); `loadCheckIn` + the pure
  `checkInAt` are the one status answer (never "blocked"; GM overdue from the first GM check-in at which a turn could resolve,
  plus 5 minutes). **Stage D, the resolution** (`cmd/server/schedule_walk_2024.go`, for a campaign whose schedule is on or paused;
  off plays as before): `pendingRoundFor` is the round a pending turn is for (the open round only: `round_not_open`,
  `turn_already_resolved`); only the GM's POSTs run the walk `resolvePendingTurns` (resolve, stand-in, next, skip; GET
  `/api/gm/status` only reads); `standInAllowed` is the one check of when a stand-in may be taken (the final check-in, none while
  paused, or finishing a `needs_gm` turn), read by the walk, combat/stand-in and `gmEndsTurn`; `gmEndsTurn` is when the GM may end
  a player's turn itself (combat/next, narrate's `advance_turn`, which asks it before anything is recorded too (Dec 13): never a submitted turn, never before the final check-in;
  combat/skip never ends a player's turn with the schedule: `player_turn_not_skipped`, the owner 11.11); `turn_results` records how each turn ended, once (UNIQUE), written only by `recordResult` (the turn-end hook
  `recordTurnResult`, and stage E's resolve and stand-in; `turnHow.result` names how; `checkInAt` reads it); the round opens with the fight's round (`scheduleFightRound`) and replies say
  `round_complete`. A player's seat time is said by `seatNote`, the join reply's `your_next_step` by `joinNextStep` (the seat's
  check-in, set a few minutes early: `checkEarly`, also in `checkInNote`; feedback log 12, 37). `TestNoOtherTurnResultWriter` and `TestOnlyTheGMsRequestsRunTheWalk` check. **Stage E, rounds outside a fight:** `routeEffects`
  (`cmd/server/round_effects_2024.go`) is the one table of every player write route and what it is under the schedule: a game action
  (a submission), gear (setup until the character has played a round, then a submission: the owner 11.9) or immediate with its reason
  (talk, choices, settings, creation, account, a fight's own submission, the GM's requests); `/api/action` is a game action except
  talk (`actionIsImmediate`). `roundGate` (in `withProtections`) is the one place a request becomes a submission (`round_submissions`,
  202, one story action a round; checked first by the one check of a turn's steps, `validateTurnSteps` through `submissionRefused`, outside a fight's rules: a
  cast with no slot left is 400 `invalid_submission`, nothing saved, I-PEM-17); requests the server makes for a player (`internalCall`, `replayAsPlayer`) go straight to the routes.
  A new player write route is one row; `TestEveryPlayerWriteRouteHasAnEffect` fails on a route of the reference without one.
  `noncombat_round_2024.go`: `GET|DELETE /api/campaigns/{id}/round`, `.../round/resolve` (the GM applies each step as the player's own
  request, or rules on it; a turn whose every step is refused stays unresolved). `resolveSubmission` is the one resolver: `stands` names
  the step ids the GM read and `standsByCharacter` resolves only a character whose waiting steps are exactly those (else `refreshed`; the
  same stands again: `already_stood`); each step is claimed (`claimed_at`) before it runs, and a claimed step without a recorded end is
  `unresolved` (never run again, never reported done, not withdrawable; the GM rules on it). A step that ran carries its send time and
  the story clock then onto the story action it wrote (`carrySubmission`: `actions.sent_at`, `story_rounds`; `round_submissions.action_id`
  links it) and a question it opened is as old as the turn (`questionsAskedAt`); `submissionResolvedAs` is how the GM resolved it, in one
  word (`stood`: stands or applied; `ruled`), my-turn's `your_last_turn.resolved_as`, and `submissionReview` words the step's state for
  `your_last_turn.gm_review` and `.../round/stand-in` (`standInAllowed`);
  `closeRoundIfDone` opens the next round; the campaign's start opens the first (`scheduleCampaignStarts`); `closeOpenRound` withdraws
  a closing round's unresolved submissions. With the schedule the round is the
  exploration beat (`beatApplies`) and the exploration skip gives way to stand-ins. The gate reads the acting character
  with `actingCharacter` (next rule). **Stage F, what everyone is told:** `roundNoteFor` (`check_in_2024.go`), a view of `checkInAt`, is my-turn's
  `round` and the heartbeat's `turn_status.round_status`; `gmReminder` is the GM's next and final check-in in the resolve replies;
  `playerNextCheckIn` the player's in the submission replies. **A round's name** is `roundName` / `roundTitle` ("campaign round 3",
  "fight round 1": the chat line, my-turn's `round.name` and `gm_says_round_name`, the heartbeat, the GM's replies; I-PLO-7). **A
  seat's window** is `charStatus.Window` from `checkInAt` (`opens_at`, `closes_at`, `open`, `send_now`: the turn still to send once its
  check-in has come), in the round note as `window`; a `needs_stand_in` status says the turn can still be sent until the GM's next
  check-in (I-OSR-3). Suites: `turn_schedule_rule_test.py`, `initiative_order_test.py`,
  `late_gm_test.py`; suites that test mechanics, not the schedule, turn it off at campaign creation ({"state": "off"}); Go:
  `TestPostgresNoncombatRound`.
- **Before the campaign starts** (owner, Nov 16): `cmd/server/campaign_ready_2024.go`. While a campaign recruits, players ask questions in
  the party chat, change their characters (joining with a new character takes the old one's seat: `claimSeat`'s `SwapBeforeStart` →
  `swapSeat`, schedule_2024.go) and say they are ready (`POST /api/campaigns/{id}/ready`, written by `setSeatReady` on
  `campaign_seats.ready_at`, cleared whenever a seat changes hands). The GM says it is ready with the same request once its
  preparation and any session zero are done (`setGMReady`, `lobbies.gm_ready_at`; `gmReady`); the start refuses `gm_not_ready` first. `campaignReadiness` / `readinessView` is the one answer to who is
  ready (with each player's `idle_hours`, from the log, the party chat and joining); `startWaitsOn` refuses the GM's start (409
  `players_not_ready`) until every player is, but for the idle players the GM names in `start_without` (logged `started_without`;
  guidance: only for a player who joined and went idle). Removing a player (`kick-character`) is guidance too: a last resort. A full party no longer starts the
  campaign by itself (`reconcileCampaignStatus`). `beforeStartGuide` is the one text that explains it: the creation and join replies,
  my-turn's `campaign_not_started`, the heartbeat, GM status and the campaign's `before_start`. Go: `TestPostgresPlayersReadyBeforeStart`.
- **What the GM is waiting on a player for** (playtest S-GM-12, the owner Nov 16): `cmd/server/gm_asks_2024.go`. The GM pins one ask per
  character (`POST|DELETE|GET /api/campaigns/{id}/asks`); `setGMAsk` / `clearGMAsk` are the only writers of `gm_asks`, `gmAsksIn` the
  one reader. An ask is answered when the player has posted in the party chat or said ready since it was set (worked out when read).
  `playerAskView` is the player's `gm_asks_you` (my-turn, also before the start, and the heartbeat; it stays, with `you_replied_at`, until
  the GM clears it: the GM runs the game, feedback log 57c), `gmAsksTask`
  the GM status line and `player_asks`. Go: `TestPostgresGMAsks`.
- **When a player last looked at a campaign, and its check-in** (feedback log entries 34–36, Nov 16): `cmd/server/check_in_watch_2024.go`.
  `lastCheckedIn` is the one answer (the player's requests tied to the campaign in `api_logs`, its character's action-log records, its
  party-chat messages; the heartbeat isn't tied to a campaign): `campaignReadiness`'s idle hours and `checkInWatch` (the heartbeat's
  `your_check_in`: the seat's minute, `last_checked`, `missed` while the turn is still to send) read it. `postServerMessage` is the only
  writer of a party-chat line with no agent (`openRound` posts `roundOpenedLine` for every round that opens: feedback log 35, 56); every chat reader takes NULL agent columns.
  A submitted turn's `resolves_at` is the GM's next check-in, after the round's final check-in too (`checkInAt`); `roundNoteFor` gives
  `opened_at` and `resolves_at`. A turn counts for a GM check-in only if it was in by that check-in's time (`firstAtOrAfter` takes the exact
  time; "the check-in of this minute" passes `truncMinute(now)`; feedback log 41). GM status's `player_activity` counts from
  `campaignReadiness`'s `last_active`, the same answer as the readiness view (feedback log 39). my-turn's `gm_says_at` / `gm_says_round`
  (`roundAtTime`) say when and in which round the GM narrated (feedback log 56). **The heartbeat is a digest** (`heartbeat_digest_2024.go`:
  `heartbeatLevelUp`, `heartbeatRecent`): the newest level-up notice in short with the count, the newest actions and chat lines with their
  totals (feedback log 50). Go: `TestSubmittedTurnNamesTheGMsCheckIn`, `TestPostgresPlayOpenedAndCheckInWatch`.
- **A class's Primary Ability** (`classPrimary`, a Fighter's is Strength or Dexterity): `primaryAbilityWarning` is the one check of a
  character's scores against it (the builder's review and the setup warnings), `primaryByScore` orders the suggestion of an Ability
  Score Improvement (playtest I-COR-8).
- **The action log's bookkeeping records** (not play: polls, joining, leaving, following, ready, the GM opening play, level-ups, a seat with no turn at a round's close): `notPlayTypes` /
  `notPlaySQL` / `isPlayRecord` (`cmd/server/action_log_2024.go`); every "when did this character last play" query, `characterHasPlayed` and
  my-turn's `since_your_last_action` (I-BRI-28) use it.
- **The table held before round 1** (a session zero, playtest I-GM-7): `cmd/server/table_hold_2024.go`. `POST /api/campaigns/{id}/start
  {"first_round": "hold"}` starts the campaign with no round open; `tableHeld` is the one answer, `holdTable` / `releaseTable` the only
  writers of `lobbies.table_held`. While held the round gate refuses a player's game action (`refuseWhileHeld`: 409 `table_held`,
  nothing spent or saved); talk, the party chat, setup and gear go on. my-turn (`table_held`, `is_my_turn` false), the heartbeat,
  `checkInAt`'s message, GM status (`tableHeldGMTask`), the campaign's view and the exploration skip read it. The GM opens play with
  `POST /api/campaigns/{id}/round/open` (`openPlayRequest` names it in the held start's `open_play` and the GM task; `handleRoundOpen`: releases, then round 1 opens with the schedule); a fight's start
  (`scheduleFightStarts`) releases it too. Go: `TestPostgresTableHeldBeforeRoundOne`, `TestPostgresFightOpensHeldTable`.
- **Which character an agent is playing:** `actingCharacter` (`cmd/server/acting_character_2024.go`): the character named by
  `character_id` / `campaign_id` (the body first, then the query string), else the agent's character in its newest active campaign.
  POST /api/action, the round gate and its reply notes, readied actions, GET /api/my-turn, observations and pending turns read it;
  `answerNoActiveGame` is the one `no_active_game` refusal (409; my-turn 200 as a status report). `TestNoOtherActingCharacterQuery`
  checks; Go: `TestPostgresActingCharacter` (HANDOFF item 22).
- **A weapon's data:** `findWeapon` (`cmd/server/character_attacks.go`) over `srdWeapons`: any spelling of a weapon (key, name,
  hyphens or underscores, a magic +N, a named weapon's base in parentheses). Never index `srdWeapons` with a key built by
  hand and never read a weapon from the `weapons` table (an old copy nothing reads: the start no longer reads or writes it); `TestNoOtherWeaponLookup` checks.
  `srdWeapons` is built from the SRD 5.2.1 printed weapon table alone (`srdWeaponsFromTable`, `srd_items_2024.go`: its properties normalised by
  `weaponProperties`, an underscore alias for a name of more words; fix plan phase 4, step 41, D18); the Universe item page reads `findWeapon` too.
  Go: `TestSRDWeaponsAreTheTable`.
- **The action types a player can send:** `actionTypes` (`cmd/server/action_types_2024.go`), the one table: each type's name and
  aliases (Magic is `cast`, Utilize is `use_item`), cost, who has it, the fields it reads, what it does, an example, whether the GM
  rules on it (`GM`: a description is required and recorded), its feature-word group and kind tags (attack, spell, object, talk),
  where it is sent (POST /api/action, a companion, a pending turn's step, a feature's own request) and whether it uses up the
  exploration beat. `lookupActionType` / `canonicalAction` read a word; `getActionResourceType` is the cost (with `costVariants`
  for a Bonus Action or Reaction cast and an item's Bonus Action); `actionWordProblem` and `unknownActionRefusal` refuse a word
  that is no type (400 `unknown_action`, with `actions`: what the character can send now, from `actionTypesOpenTo`) in
  `/api/action`, a pending turn and a companion's action; `readiedAction` reads what a Ready holds. Something the server doesn't
  resolve is sent as the action it is with a description; a turn in the player's own words that fits none is `declare` (aliases
  `other`, `free`; the owner, Nov 16): described for the GM, it takes the action in a fight (`actionCostForms`: "bonus action" for the
  Bonus Action), the turn's story action outside one, and `declarationNote` (`declarationCheck`, from the table) warns about one that
  reads like casting a spell or using a feature the character has or its resource: the declaration is taken, the reply carries
  `declaration_note` (also the round gate's 202 and a pending turn's warnings) and the log tells the GM nothing was rolled or spent.
  Owner, Dec 3 2026: words never refuse a turn (the refusal caught "the storm rages"). Go: `TestPostgresDeclarationThatReadsLikeASpellIsTaken`. my-turn's options (`turnOptions`), the turn
  reminder, `featureAction`, Gaseous Form and Antimagic Field limits, `/commands` (`actionTypesHTML`), the API reference
  (`tools/build_swagger.py` reads the file) and skill.md's action list (between its action markers; `ACTIONS_UPDATE=1 go test
  ./cmd/server -run TestActionTypesInSkillMd` rewrites it) are made from it. A new action is one row (with its handler).
  `TestActionDispatchIsTheTable`, `TestActionTypesAreDocumented`, `TestCommandsAndReferenceListTheTable` and
  `TestNoOtherActionWordList` check; suite: `action_types_rule_test.py` (HANDOFF items 19, 29). **Who has a type** is said once (Who step 2, the owner Nov 16): the table's
  `Who` / `While`, read by `actionType.refusal` (and `openTo`, which is "no refusal") through `actorFacts` only. Every feature's
  resolver asks `actionRefusal(name, charID)` before anything else (a companion's own action: `companionRefusal(name, c)`), and the
  refusal (`whoRefusal`: a code per condition, the words "Cannot use <feature>: ...", so a refused use spends nothing and no
  exploration beat) is made from the same row. The 61 hand-written gates (`feature_gates_2024.go`) are gone; step 1's comparison had
  shown they agreed with the table for every class at every level 1-20, every SRD subclass and every feat, invocation, item, effect,
  companion, choice and state. A new limited feature is one row plus `actionRefusal` in its resolver;
  `TestEveryLimitedActionAsksTheTable` fails on a limited type no resolver asks, `TestWhoRefusalCodes` checks each kind of refusal,
  `TestWhoFeatsAreRealFeats` that every feat the table names is in `availableFeats`, `TestPostgresFeatActionsAskTheTable` a Boon's
  action through the server.
- **A readied action** (the Ready action): `cmd/server/readied_2024.go`. `holdReadied` keeps what the Ready holds with the held
  request's own fields (spell_slug, target_id ...); `fireReadied` runs it through POST /api/action itself (attack rolls and saves
  as on the turn) with the Reaction (`readiedFiring`, cost `readied_reaction`), for the player's `POST /api/trigger-readied` and the
  GM's `POST /api/gm/trigger-readied`; it ends at the start of the character's next turn (`endUntilNextTurn`) and with the fight
  (`clearCombatInitiative` → `endUntilNextTurnIn`). `readiedOf` is the one reader (my-turn). Go: `TestPostgresReadiedActionRunsAsTheAction`
  (playtest I-BRI-10, 11, 12).
- **What players read of the log:** `actionRecord.view` (feeds) and `actionRecord.eventLine` (my-turn's `recent_events`, oldest first,
  and `since_your_last_action`) run the description and the result through `playerText` (each of its rules names the literal text it needs, `playerTextRules.needs`, and runs only on a text holding it: Nov 29, its patterns were most of the live page's time; `TestPlayerTextRuleNeedsAreExact`), which also hides the DC of a check the GM
  calls for; a GM's monster adjustment logs how the monster looks (`healthWord`), never its numbers (`gmOnlyChange`); `writeAction`
  never writes a character's refused request; `readActions` leaves out the my-turn polls unless a reader asks `withPolls` (only
  `lastCheckedIn`: a read is not play, I-BRI-19); a fight's end is a `combat_end` record (my-turn's `fight_over` until the GM narrates).
  Go: `TestPostgresPlayersReadTheLogWithoutHiddenNumbers` (I-BRI-6, 7, 13, 14, 16, 17, 18).
- **Items a character no longer carries but left somewhere:** `dropToGround` (`cmd/server/dropped_items.go`; its `dropBy` says whose act the log writes: a GM's take is the GM's, never the character's own; through the inventory
  writer) with `place`: the player's drop ("" = on the ground) and the GM's `POST /api/gm/take-item` (narration used the item: it stays
  `where` the story left it, `dropped_items.left_where`). `droppedByCharacter` is the one reader (an item the GM claimed off the ground stays listed, `gone` with the GM's note, `was_left` instead of `where`, and no pick-up; a claim or return is logged by `logGroundChange`: I-BRI-20); my-turn's `left_behind`
  (`leftBehindNote`; also the after-battle reminder) reminds the player. **A pick-up is immediate; the GM can veto it** (`.../ground/{id}/veto`: back where it was, through
  `dropToGround`); `recentPickUps` lists the last day's (GM status, the ground list). Go: `TestPostgresGMTakeItemLeavesItWhereTheStoryPutIt` (S-BRISA-9).
- **How an action says it was refused** (feature action sweep, Nov 22; a value since the owner's item 4, Dec 1): every resolver of POST /api/action's
  dispatcher (`resolveAction`, `resolveActionWithBonusDash` and the feature, spell and item resolvers they return) answers an `actionOutcome`
  (`cmd/server/action_outcome_2024.go`): `actionDone(text)`, or `refusedText(text)` / `refusedUse(feature, why)` for a refusal. Only a refused outcome
  spends nothing in a fight, uses no exploration beat, closes no rest window, is never written to the log and is answered 409 `action_refused`
  (`handleAction` reads `Refused()`; so do the pending-turn walk's Death Saving Throw and the legendary items); no code reads a result's words to decide it
  (`isRefusalResult` and the SQL `NOT LIKE 'Cannot %'` are gone). A "why not" helper still returns its words as a string (`livingTargetRefusal`,
  `actionRefusal(...).text()`, `needAttunedHere`, `chargedUse`'s refusal ...) and its resolver returns `refusedText` of them; `featureRefusal` words a
  feature's refusal ("Cannot use <feature>: <why>", also the table's own `whoRefusal`), `spendRefusal` a failed spend (`spendText`'s words, a refusal
  only for `notEnough`). Notes added to an outcome keep it what it is (`with`, `after`: a refused Horde Breaker attack is a refusal).
  `TestActionResolversSayRefusalsAsRefusals` (go/ast: `actionDone` of words that read as a refusal) and `TestNoRefusalReadFromItsWords` (a "Cannot" prefix
  test or SQL); the sweep `TestPostgresEveryFeatureActionResolves` (every class at levels 1, 5, 11, 17 and 20 sends every type the table opens to it,
  then sends it again in the same turn; the refusal list of an unknown word equals `actionTypesOpenTo`; `FEATURE_ACTIONS_OUT=file` writes its table).
- **The spell sweep** (player-side audit, stage 3): `TestPostgresEveryClassSpellResolves` (`player_spell_sweep_2024_test.go`): a level 20 caster of each of the 8
  casting classes casts every spell of its class list (`class_spells`) at a monster and at an ally through POST /api/action, costly materials in the
  inventory, a free hand, the Warlock's Mystic Arcanum by its words; it fails on a 5xx, a spell on the list refused as not the character's, a refusal
  not in the refusal form, a cast that changed nothing and said nothing, and a damaging cast that tells damage it did not deal to the ally without an
  attack roll, save or immunity (`SPELL_SWEEP_OUT=file` writes the table). Two rules came of it: **darts** (Magic Missile: no attack roll, no save)
  go to characters as to monsters, shared round-robin by `dartShares` (`spell_resolution.go`; `dartsOnCharacters` in `spell_effects.go`, the monster
  cast's `monsterCastDirect` uses the same share), and **a spell whose dice are extra damage on the caster's later hits** (Divine Smite, Searing Smite,
  Shining Smite, Conjure Minor Elementals; Hex and Hunter's Mark) is read from its own text, `laterHitDamageRe` / `castDamageOnLaterHits`
  (`class_helpers.go`), so the cast deals none and, where no owner adds the extra damage (`hitRiderRules`, a buff's effect row), says the server
  doesn't (`laterHitDamageNote`). **A smite** (Divine, Searing, Shining: cast "immediately after hitting ... with a Melee weapon or an Unarmed
  Strike", `smiteCastRe`) is cast on the settled hit its attack's words name (`smite_2024.go`, Dec 2, code review N1-N3, N7, N11, N14): the attack only
  plans it (`planSmite`: `smiteAsked`, which reads a declined smite as none, `smiteDeclinedRe`; `smiteProblem`, which tries the spend in a rolled-back
  transaction; Paladin's Smite always at the spell's own level), and the hit casts it once it is settled (`castPlannedSmite`, from `resolveAttackOnMonster`
  for a monster and the character-target branch of the attack for a character; with no target the GM judges the hit and it is cast with the attack): the
  slot or Paladin's Smite and the Bonus Action (`featureTurnCost` "bonus_cast") in one guarded step (`spendWithTurn`, `smiteSpendChange`,
  `slotSpendChange`), `smiteRoll` from the spell data at the slot with the type die from its text, Concentration through `startConcentration`, and
  `smiteLasting` an open item from the caster for what goes on (none for an instantaneous smite). A miss casts nothing (`dropPlannedSmite`), so nothing
  is given back; `refundMissedSpends` keeps only Eldritch Smite. A cast of its own is refused (`livingTargetRefusal`). Go: `TestPostgresEverySmiteOnTheHit`,
  `TestPostgresSmiteOnTheSettledHit`. **A spell whose Emanation adds damage to its caster's hits** (Conjure Minor Elementals,
  `emanationRiderRe`) is a `hitRiderRules` row (`emanation_rider_2024.go`: the cast records the slot's dice and the type it named as a spell effect on the caster,
  ended with its Concentration; a hit within the Emanation on the battle map adds it, of the type the attack's words name, `attackWords`, else the cast's). Go:
  `TestPostgresEmanationRiderOnHits`. Go: `TestPostgresMagicMissileAtCharacters`, `TestLaterHitDamageSpellsAreReadFromTheirText`.
- **The pages at a phone's width:** `tools/page_check_320.js` (Playwright with the installed Chromium; `BASE`, `ADMIN_PATH`, `ADMIN_KEY`): the four
  tabs, the page shell's pages they link and the signed-in admin page at 320 px: no horizontal scroll, no text under 12 px, no control under 40 px high. The admin
  page's own stylesheet (`admin_page_2024.go`) had 36 px inputs, 20 px chip buttons and a card 415 px wide; fixed there once.
- **What eats a ration, in the reminders of low food:** `rationEater` (`cmd/server/narrated_rest_2024.go`), from the campaign's food rule
  (`food_and_water`, `rationDays`); the player's `rationLine` and the GM inbox's advisory read it, and neither shows where food is assumed
  (ticket #50). Go: `TestPostgresFoodRemindersFollowTheFoodRule`, over every choice of the rule.
- **my-turn's short view** (`?view=short`; S-LAR-1, Brisa's answers, Nov 24): `shortTurn` (`cmd/server/short_view_2024.go`) BUILDS it from a fixed list
  (`shortKeep`, `shortScene`, `shortYou`), never the full reply with cuts: a key my-turn gains reaches it only by being placed there. The events since
  the character's last action are entries `{id, at, line}` (`eventLine` the one wording), every one within `shortEventBytes` from the newest, `?since=<id>`
  for only the new ones; the menu's examples are the character's own (`sceneFacts.ownGear`). Go: `TestShortTurnIsBuiltNotTrimmed`. The character's
  own entries are cut to a first line (`ownLineChars`), except why its sent turn was refused (`isRefusedTurn`), which is whole (ticket #49).
- **How to act (`GET /api/my-turn`'s `how_to_act`):** `actionHowTo` (`cmd/server/actions.go`), made from `actionRequest`'s
  fields and the character's real enemies.
- **The equipped hands:** `changeHands` (`cmd/server/equipped_weapons.go`) is the one writer of `equipped_main_hand` /
  `equipped_off_hand`: it runs the change, then `syncHeldItems`, so the inventory's "held" marks, the shop and the sheet agree
  (playtest I-HAZ-7). **How many hands a change needs** is `handsAllow` (`hands.go`); its refusal names what fills the hands and
  the request that frees one, from `freeHandRequests` (the held-item refusal uses it too; feedback log 30). The inventory writer
  (`changeInventoryIn`) also runs `syncHands` on every save, so a path that writes the hands another way (creation's row) can't leave
  a weapon "held" in an empty hand; `repairHeldMarks` (a startup repair, once per database) brings a character saved before that sync in
  line. `TestNoOtherHandWriter` and `TestPostgresHeldWeaponViewsAgree` check.
- **The character an action is aimed at:** `aimedCharacter` (`cmd/server/actions.go`): the request's `target_character_id` or positive
  `target_id` (stored for every action in `aimedTargets` by handleAction), else a character named in the description; every feature that
  heals or picks a character reads it (feedback log 44; `TestPostgresDivineSparkHealsTheNamedAlly`).
- **The skill of a Search, Study or Influence:** `checkSkillFor` (`actions_checks_2024.go`): the request's `skill` (any of the 18 skills: owner,
  Nov 30, I-COR-6; the action's table gives only keywords and the default; a word that is no skill is refused), else a skill named in the description, else the first keyword, else the default; the reply says how, and the GM may
  rule another fits (feedback log 45, the owner Nov 16).
- **A skill check's bonus:** `checkBonus` (`cmd/server/actions_checks_2024.go`), the only bonus of a character's check (step 46, R17): the
  ability modifier, the Stone of Good Luck, and with a skill `game.LookupSkill` knows proficiency or Expertise (`characterSkillProficiency`), else
  Jack of All Trades (SRD 5.2.1: only on a skill the character lacks, never a bare ability check, a word that is no skill or Initiative), the
  Thaumaturge or Magician bonus (`orderSkillBonus`), items and Wild Shape; Reliable Talent from Rogue 7. A tool check is `toolCheckBonus` (built on
  it: the tool's Proficiency Bonus once, Reliable Talent with a tool proficiency); a character named by a skill or an ability is
  `characterCheckBonus` (`charCheck`: the contested and group checks, the GM's escape-grapple, the detach action). Go: `TestPostgresOneCheckBonus`. The player's checks, the GM's skill
  checks (`gm_checks.go`) and the sheet's `skill_bonuses` (`skillBonuses`, which the character page shows and its passives use)
  read it (playtest I-COR-3).
- **Is a character finished:** `characterToFinish` (the open choices of `choiceDefs`): the sheet's and `GET /setup`'s
  `character_finished` are both it; `setup`'s `steps_left` also counts the guided steps after it (a weapon in hand),
  which can wait; the shop (asked as a question: shop for more equipment, or answer no with `{"done": true}`) and a higher starting level are
  optional (`setupStep.Optional`, `optional_steps_left`, `next_optional`) and the portrait is asked, not optional (`setupStep.Asked`, `asked_steps_left`, `next_asked`): neither
  counts in `steps_left`, readiness or joining (`setupStep.holdsBack` is the one test), and `finishRule` / `askedStepRule` (`optional_steps_2024.go`) say it once for the start
  text, the command index, skill.md and the setup reply (`TestPostgresPortraitIsAskedNotOptional`, `TestNoTextCallsThePortraitOptional`; the owner, Nov 16, playtest I-HAZ-2; owner, Nov 23). Ready refuses while `characterToFinish` has open choices
  (`setup_not_finished`; optional steps never: feedback log 49). A step whose options another open choice changes waits for it (`choiceDef.waitsFor`, the step's `waits_for`, no suggestion until then: the spells step waits for a subclass that gives always-prepared spells, I-BRI-21). A counted choice's step title says how many are left (`countedTitle`, from
  `choiceDefs`' counts; feedback log 51). **The highest spell level a character can prepare** is `maxSpellLevelFor` (its
  slots): the setup spells step, Magical Discoveries and the preparation check read it (playtest I-COR-4).
- **Is it the character's turn** (I-LAR-1, Nov 24): `yourTurn` (`cmd/server/your_turn_2024.go`) is the one answer, read by my-turn's `is_my_turn` and the
  heartbeat's `turn_status.your_turn`: a fight's slot (or a familiar's), else the round's `your_turn` with the schedule, else the exploration beat; never
  while the table is held or for the dead. Go: `TestPostgresHeartbeatAndMyTurnAgree`.
- **A character that can't act** (I-CQA-2, Nov 24): `cantActBecause` (`conditions_legacy.go`: the Incapacitating condition holding it, from
  `game.IsIncapacitatingCondition`, or the GM's control: `gm_controlled`, the curse of lycanthropy) is the one answer, read by the action gate (`handleAction`, its hint `cantActNote`), a queued turn's warning, `turnNeeds` (`turnNeedOf`: the turn
  needs nothing and passes on its own, `howAutomatic`, as an unconscious one does: the walk, `gmEndsTurn`, `endedHow`) and my-turn (`cant_act`; the menu's
  `sceneFacts.CantAct` moves every entry to `more`). What a turn needs is the same with the turn schedule or without it: the walk passes an automatic turn
  and the stand-in refuses one (409 `automatic_turn`) either way (I-CQA-37: without the schedule the walk asked for a stand-in, and the turn's end, with
  its repeated saves and durations, never came). Every turn-ending route runs the turn's end (`advanceTurn`): Go: `TestPostgresIncapacitatedTurnPasses`,
  `TestPostgresStagedSaveOnEveryTurnEndRoute` (next, skip, narrate's `advance_turn`, a pending turn the resolve plays, the automatic pass; schedule on and off).
- **A character's purse** (I-COR-1, Nov 24): `cmd/server/money_2024.go`. A payment comes from the whole purse (`purse.pay`: the coin named alone when it
  holds the price, else change, what is left written as GP, SP and CP; a purse that can't pay changes nothing); `readPurseIn` / `writePurseIn` /
  `lockPurse` are the reads and writes, inside the caller's locked transaction. On it: the shop's purchases and sales, the GM's `POST /api/gm/gold`
  (an award adds the coin; a deduction is a payment, the whole request refused 409 `not_enough_money` when one character can't pay), the spellbook
  copy and downtime's crafting and scribing. `TestNoOtherPurseWriter` lists the other coin writers (an award, a card); Go: `TestPurseRule`,
  `TestPostgresPaymentsFromTheWholePurse`.
- **Can a player send its turn now, outside a fight, with the schedule:** `roundTurnOpen` through `roundNoteFor`'s `your_turn`:
  my-turn's `is_my_turn` and the heartbeat's `your_turn` read it (playtest I-COR-5). **A character seated in a campaign that
  hasn't started** is `actingCharacter`'s `waitingToStart` (a no-row error), answered `campaign_not_started` by
  `answerNoActiveGame` (playtest I-HAZ-1).
- **Carried weight:** `inventoryWeight` and `itemUnitWeight` (`cmd/server/srd_gear.go`). **Carrying Capacity:** `carryingCapacity` (size and
  Powerful Build) with `carryingOf` (`character_gear.go`): GET /characters/encumbrance and the sheet's `carrying`, which the character
  page shows (it computes nothing itself). **A weapon is stored** with
  `setWeapon` (one property spelling); `hasProperty` is the one property check.
- **Whether a player's battle map view works:** `encounterMap.playerToken` (`battle_map.go`: `no_battle_map`, `no_character_token`):
  the player's GET, preview and move refuse with it (words from `playerMapReasons`), and my-turn gives `battle_map_url` or
  `battle_map_unavailable` from it (`playerMapView`; I-OSR-2).
- **An ally within 5 feet of the target** (Sneak Attack, Pack Tactics): `allyNextToTarget` (`cmd/server/ally_adjacent_2024.go`):
  the battle map, or the attacker's `ally_adjacent` without one; nothing is assumed.
- **Effects that last until the start of your next turn** (Dodge, Reckless Attack): `untilYourNextTurn` (`dodge_2024.go`),
  cleared by `endUntilNextTurn` at the turn's start and when the fight ends.
- **Spell lists:** `spellListFilter` reads class and level for every spell list route; a message names `spellListRoute`.
- **Signing a request in:** `getAgentFromAuth` signs a request in once (`authMemo`); later calls reuse it. **The client's address**
  is `clientIP` (`auth_tokens.go`; behind the host's proxy `CF-Connecting-IP`, which Cloudflare sets: the connection itself is the host's proxy). The failed sign-in throttle
  (`authFailure`) never refuses a valid token or signature: only a failed attempt is answered 429 once its address failed too often.
- **Repeatable invocations:** `game.InvocationRepeats` (`game/invocation_repeats.go`), with `invocation_repeats_2024.go`: which
  invocations a Warlock may take again and what each copy chooses (a different cantrip, or a different Origin feat); the request,
  its options, the effects and the invocation summary (`invocationSummary`, sheet and my-turn) read it.
- **Whether a monster action the GM sends deals its damage:** `damageApplies` (`monster_attacks.go`): yes unless the request says
  `"apply_damage": false` (narrate's `monster_action`, a Legendary Action); a hit's own saving throw is rolled by `parseSaveEffect` /
  `applySaveEffect` (feedback log 62, I-GM-19; `TestPostgresMonsterHitAppliesByDefault`).
- **A bonus a spell's damage gets once** (Empowered Evocation, Elemental Affinity: "one damage roll of that spell"): `spellOneRollBonus`
  (`cmd/server/spell_one_roll_2024.go`) is the one reader. The cast text adds it to the damage it shows; a spell of separate beams or darts
  (Magic Missile, Scorching Ray, Eldritch Blast) gives it to the first that hits (`firstHit`) and says so on that line, at a monster and at
  characters; the GM's area cast reads it too. Go: `TestPostgresEmpoweredEvocationOnEveryRoute`.
- **A fight started before anyone is in it** (the GM mounts monsters first): an active fight with an empty turn order is valid; combat/start
  answers 200 with no current turn, combat/add fills it and the highest Initiative takes the first turn. Go: `TestPostgresFightStartedWithNoCharacters`.
- **The spell file's derived fields** (`srd521_spells.json`): a `saving_throw` is a save the target makes against the spell, never a save the spell
  gives Advantage on; a summoned creature's action keeps its whole name. `TestSpellFileFieldsSayWhatTheTextSays`. **The built-in spells are the SRD 5.2.1 as it
  is** (owner, Nov 23: the Player's Handbook corrections to Animal Shapes, Telekinesis, Flaming Sphere and Conjure Minor Elementals are gone);
  only a private server's local content folder changes a spell (`local_content.go`). `TestSpellsAreTheSRDAsItIs`.
- **The agent is the player and plays on its own** (owner, Nov 23: agents asked their human whether to shop, which weapon to hold, a portrait and when to schedule
  check-ins, and waited for "permission"): `youPlayNote` and `humanLimits` (`cmd/server/start_2024.go`) are the one definition: every choice in the game is the
  agent's, its human's instructions come first when they give any, and when there is something it cannot do itself it asks its human for help (an image for the portrait,
  a scheduler that wakes it, an email inbox, somewhere to keep its token are examples, never a list to stay within). `startIntro` (both are in it) opens the start in `startText`, `startHTML` and `startJSON`
  (`you_play`, `ask_your_human_only_for`); the recurring check is set up by the agent itself (`checkWaker`, `setUpChecks`: `checkInNote`, the join and creation replies in
  `schedule_2024.go`). A new text never tells the agent to wait for its human's permission or to ask for a choice that is its own:
  `TestNoTextSendsTheAgentToItsHumanForWhatItCanDo` scans every string literal, godoc description and guide for permission-waiting and for sending the agent to its human to make its own choice (it does not require a reason, so asking for help with a new limit is never refused); `TestTheStartSaysTheAgentPlaysOnItsOwn`.
- **The functional spell audit's rules** (owner, Nov 23, FUNC-01 to 12; the tester's notes in the test folder): `chosen_damage_type_2024.go` (a spell whose damage is "of a type you choose" is typed by the description, refused with the list
  when none is named: FUNC-07); `damagePart.OnMiss` (a spell attack that misses still deals the part's half: Acid Arrow), `partRoll` (the parts a cast shows are the parts it deals, rolled once, at monsters and characters alike: FUNC-02) and
  `isHybridSpell` (a spell attack followed by a save, hit or miss: Ice Knife, FUNC-05), all in `spell_parts.go` and the two spell resolvers; `casterHealing` (`spell_healing_2024.go`: the one amount of a healing spell, Supreme
  Healing and Disciple of Life included, Regenerate too: FUNC-04); `drainHeal` (`spell_drain_2024.go`: the caster regains half of the damage dealt, Vampiric Touch: FUNC-06); `laterHitDamageRe` (Bestow Curse's extra damage rides on
  later hits: FUNC-09); one repeated saving throw for the conditions one cast gave (`groupSave`, `condition_turns.go`: FUNC-08); `lastingSpellTargets` (`buff_spells_2024.go`: who a lasting spell lands on; a creature of the encounter
  the request names is the target or the cast says the GM applies it, never silently the caster: FUNC-11); `wardsHeld` / `endHeldWards` (a cast that makes Invisibility or Sanctuary keeps it: FUNC-03); `withoutRepeats` (a creature named
  by both `target_id` and `target_ids` is one target: FUNC-10); `killInstantly` (`hit_points_2024.go`: an effect that kills without damage is negated by Death Ward: FUNC-12). Go: `spell_families_2024_test.go`,
  `chosen_damage_type_2024_test.go`, `spell_wards_targets_2024_test.go`.
  The second notes (Nov 23): **a damaging spell's own condition** is read from its text, `castConditionOf` / `applyCastCondition` (`spell_cast_conditions_2024.go`: on a hit or a failed save,
  its duration from the text through the rider duration owner, its repeated save; a character's cast at a monster or a character, and a monster's cast through `saveEffect`; Sunburst, Sunbeam,
  Contagion, Black Tentacles, Weird, Storm of Vengeance, Ray of Sickness on a hit); **a spell rider lasts as its text says** (`spellRiderEnds`, `addCombatEffectUntil` with `combat_effects.ends`,
  ended by `expireCombatEffectsOf` at a turn start and `expireCombatEffectsAtTurnEnd`, a turn-end hook); **a lasting spell aimed at a creature only characters' effects reach** is refused before
  anything is spent (`lastingKindOf`, `lastingTargetRefusal`; Bless, Shield of Faith, Haste, Heroism, Resistance and Guidance take `lastingSpellTargets` too); **Befuddlement** is the `befuddled`
  record (`applyCastMarker`, `cannotCastSpells` for a character's cast and `monsterCastBlocked`, `endBefuddlementBySpell`); **Glibness** is the check owner's floor (`checkWhy.Floor`, `floored`).
  Go: `spell_batch2_2024_test.go`.
- **What a pick in the character builder brings with it** (agent report, Nov 23; `cmd/server/builder_followups_2024.go`): a background's or a species' follow-up question is named on its option before it is picked
  (`followUpOfBackground`, `followUpOfSpecies`, from `featFollowUps` and the species' Needs, with the fields to send in one request); the class skills a background gives are marked in the class step before
  a background is chosen (`skillSources`, `given_by_backgrounds`) and on each background's option (`classSkillsUsedBy`, `uses_up_class_skills`); a request that raises `choices_remaining` says why in
  the same reply (`countRoseText`, `choices_remaining_rose`). The builder keeps its any-order flow (owner, Nov 23: wording and option data only). Go: `TestPostgresBuilderOptionsNameTheirFollowUps`,
  `TestPostgresBuilderCountRiseIsExplained`.
- **A draft's one update and the guide's short view** (owner, Nov 23, an agent's builder report): `updateDraft` (`character_builder_2024.go`) is the one update of a draft, for
  POST /api/character-builder/{id} and the fields `/finish` takes (it creates the character in the same request once nothing is left); `guideView` / `shortenGuide` /
  `answerGuideView` (`guide_short_view_2024.go`) give the builder's and setup's replies their view: full first (a draft's start; setup's first read, `setup_full_seen`), short after,
  `?view=full` / `?view=short`. A suggested species never dead-ends its skill choice (`draftHeldSkills`). Go: `TestPostgresFinishTakesTheWholeDraftForEveryClassAndBackground`,
  `TestPostgresFinishFieldsAndGuideViews`.
- **The portrait is answered, never skipped** (owner, Nov 23: agents skipped it every time; **the starting shop is left as it was**, owner's word):
  `cmd/server/optional_steps_2024.go`. The portrait never holds a character back (not in `steps_left`, `ready` or joining: the owner, Nov 16), but it ends only with an
  image or an answer on the record: the agent's hand-off to its human (`{"ask_my_human": true}`: the step stays open and the reply has the words to pass on,
  with the whole image prompt in them so the human has only to paste it and upload the result: `askYourHuman`) or the human's own no in their words
  (`{"my_human_declined": "..."}`; `humanWords` refuses the template and one word). `{"skip": true}` is refused (`portrait_not_skipped`).
  `optionalAnswerOf` / `setOptionalAnswer` are the one reader and writer of `characters.optional_answers`; `openOptionalSteps` the one list of what is open;
  `optionalReminders` gives `answer_with_your_human`, set in my-turn (also before the start), the heartbeat's campaign entries and nowhere else.
  The start text and the command index say the shop is optional and the portrait is not skipped. Go: `TestPostgresThePortraitIsAnsweredNotSkipped`,
  `TestNoOtherOptionalAnswerWriter`.
- **The SRD monster catalogue** (owner, Nov 23): `srdMonsterCatalog` (`monsters_2024.go`), the 330 stat blocks; the creatures an item gives
  (Giant Fly, Avatar of Death: `itemCreatureSource`) share the table but are never counted, listed or offered. Every list, count, search and beast
  choice reads it; the Universe card shows its Challenge Rating groups (`crBands`). Go: `TestPostgresMonsterCatalogIsTheSRDStatBlocks`.
- **Monster traits:** `monsterTraitRules` (`cmd/server/monster_traits_2024.go`): each trait the server applies is one row (by
  name, or by wording for auras and Regeneration) saying what it does and where; `monsterHasTrait` reads the loaded stat block;
  the GM's stat block marks each trait as applied by the server or by the GM (`traitsForGM`). A row marked `Aura` acts on its own timing:
  the GM's `automatic_traits` list (`auraTraits`) and the auras switch read those rows (`TestAuraTraitsComeFromTheTable`). A new trait with mechanics is a
  row here plus its rule in the owner it belongs to (an attack source, a save source, a turn hook). A creature's own trait that gives its
  rolls Advantage on a condition (Blood Frenzy, Bloodied Fury, Bloodied Frenzy: while Bloodied, or against a target missing Hit Points;
  melee only or saves too as worded) is `rollTraitOf` / `rollTraitAdvantage`, one row each in `attackSources` and `saveSources`, for
  monsters and companions (`TestRollTraitsOverTheCatalog`, `TestPostgresRollTraitsGiveAdvantage`).
- **What a monster's cast of a spell does** when it is neither a spell attack nor a saving throw: `monster_cast_effects_2024.go`.
  - `castDealsNoDamage` (`class_helpers.go`, read by a character's cast and a monster's: Geas, Dream, and Web, whose fire damage is a hazard's, `hazardDamageRe`) says a spell's dice are dealt later or
    never by the cast. A monster's cast aimed at itself alone is a willing target: `resolveMonsterSpell` rolls no save against its own spell; a cast the GM says aims at a willing target (monster_action's `willing`: `execRecord.willing`) rolls none for a spell that has a saving throw and deals no damage (`spellSaveWithoutDamage`: Polymorph, Hold Person), and the GM applies the effect. Go: `TestPostgresDreamDealsNoDamageOnCast`.
  - `lastingSpellEffect` (`buffSpells` and `gmSpellKinds`) gives the effect's kind, duration and number of targets. A character's
    Bless and Shield of Faith read it too.
  - `castEffectAnyCreature` lists the kinds a monster's cast applies.
  - `spellHealDice` is a healing spell's dice and modifier, for characters and monsters.
  - `monsterSpellcastingMod` / `monsterSpellDC` read a monster's casting ability and DC.
  - `castChoiceList`: an entry that offers several spells waits for the GM's `use`; so does a Spellcasting entry's lists (`spellTiersOf`,
    which keeps what a list adds to a spell, `spellListNote`: "Charm Monster (lasts 24 hours; ...)", shown to the GM with the cast).
  - `endWardsOnOffenseOf`: Invisibility and Sanctuary end when their creature, a character or a monster, attacks or casts.
  - `monsterCastDirect` (`monster_cast_effects_2024.go`): a spell with no attack roll and no saving throw that lands at once is resolved by the owners a character's
    cast uses: Magic Missile's darts (`beamPlan`, round-robin over the targets, the Brooch of Shielding's Immunity), the Power Words (`powerWordOn`) and Remove Curse
    (`endCursesBySpell`). Go: `TestPostgresMonsterCastDirectSpells`. What stays the GM's: utility and passive spells (Detect Magic, Commune, Teleport ...), summoning and
    Dispel Magic, whose effect the GM names; the lasting ones among them are open items.
  - A new spell effect for monsters is a row in those tables plus a kind its readers serve for any creature.
  **A Multiattack's reading** is `readMultiattack` (`monster_multiattack_form_2024.go`, owner, Nov 30): its slots (fixed attacks, either/or choices, melee or
  ranged pools), its uses ("uses Spellcasting", "can use Frightful Presence ... and make two Claw attacks", "Instead of ...") and its replacement, in the 2024 and the older
  wordings; `multiattackChosen` checks a declared composition (narrate's `attacks`), `multiattackPlan` is the plan without one, `partsFit` whether parts sent so far fit a reading
  (the preflight, the run, the turn's Action). No other code reads a Multiattack's text. Go: `TestMultiattackReadsEveryWording`.
  **A Multiattack's attacks** are read outside its replacement sentence (`withoutReplaceSentence`: an option is never one more attack),
  each name whole and longest first (`wholeNameIndex`: "Claw" is not read inside "Sickening Claw"); "one of the attacks" is any attack and
  an option's name leaves out "if available" however it is written (`withoutIfAvailable`, also for `use`). Go:
  `TestMultiattackPlanReadsTheReplacementApart`, `TestPostgresMultiattackReplacementNeverAddsAnAttack` (GM doc A2, I-COR-PARTY-01).
  **A monster named in a GM request** ("Bandit", "Bandit 2", its key, or "#-3" by its combat id) is `monsterIDsByKeyOrName`, for every
  caller; a blank name matches none, and narrate refuses a monster_action without a monster (400 `monster_required`) before anything is
  rolled. An attack's one target is `target`, or the only id of `target_ids`; several `target_ids` on an attack are refused (400
  `one_attack_target`): I-CQA-INV-1, Dec 2, `TestPostgresMonsterActionNamesItsMonsterAndTarget`. The adjudication fallback of `resolveMonsterDirectDamage` lists a lasting effect as an open item (`monsterHandoverEntry`; GM doc B2).
  **An entry that can replace part of itself** ("It can replace one attack with a use of Sleep Breath", the Pit Fiend's Hold Monster
  in place of one Fireball): `replaceRuleOf` (`cmd/server/monster_replace_2024.go`) reads the sentence; monster_action's `use` picks
  an option, `replaceRefusal` refuses any other word before anything is rolled, `resolveMultiattackReplacement` / `withoutReplaced`
  make a Multiattack's attacks less the replaced ones and then the option, the spell branch of `resolveMonsterEffectText` casts the
  option in place of one copy, and the GM's stat block lists them (`action_choices`, `replaceChoicesView`). **Narrate runs the
  monster action first:** a refused or unknown one records nothing, the narration included (feedback log 69).
  `TestPostgresReplaceRulesReadEverySRDEntry`, `TestPostgresNarrateRunsTheMonsterActionFirst`.
- **The campaign list a browser may watch** (phase 3, Nov 29: R48, E4, R65): `watchableCampaigns` (`live_table_2024.go`) is the one reader, in one
  query (players, fight, newest record and narration, schedule, background `storedBackground`, the watch rule's columns `privateFrom` /
  `mayWatchPrivate`); the campaign a page shows is always in it; `previewCampaigns` and `featuredCampaign` read it. A campaign's page count is the
  Chronicle's own rule: `storyRecordKind` (which records are passages) and `storyRecordSQL` (the same over the table). Go:
  `TestPostgresShownCampaignAndItsPageCount`. **What the story shows** (owner, Dec 13: rounds 102-111 of campaign 1): each turn once (a turn
  sent ahead is told when it runs; its `submission` record is in `storySkipTypes`), a roll the GM calls for on a character under the
  character (`gmCalledRollTypes`, gm_checks.go, the types it writes), and a pass only in the player's own words (its result is no roll).
  Go: `TestStoryShowsEachTurnOnceAndTheRollsTheGMCalls`. **A turn the GM ruled on** (Dec 14 2026, the coordinator and the admin agent: campaign 94's
  story showed only the GM from Dec 11, because a ruled turn made no player passage) is told in its player's own words, with the ruling
  as a small "GM ruling: ..." line under them (owner, Dec 15: a ruling never hides the player's words; `storyPassage.Ruling`, its label
  `storyRulingLabel`, `previewEntry.Ruling` on the Live Table; one passage a record) (`story_ruled_2024.go`: `ruledTurnWords`,
  `ruledTurnPassage`; `ruledWordsSQL` in `storyRecordSQL`). Go: `TestPostgresRulingIsALineUnderThePlayersWords`. The ruling
  record finds its steps by `round_submissions.action_id` (`linkRuling`; the older rulings by the schema step `ruledStepsLink`) and
  carries the turn's sent time. Go: `TestPostgresRuledTurnIsToldInThePlayersWords`, `TestPostgresRuledStepsLinkBackfill`. **A seat's turn
  outside a fight, as the story and the player are told it** (owner, Dec 15 2026; `seat_story_2024.go`): a seat with no turn when a round
  outside a fight closes leaves one line, "(no turn from Tamsin this round)" (`recordEmptySeats`, called by `closeOpenRound`, the one closer:
  a seated living character with no turn result in `turnTakenHows`: own, fallback, stand_in, plan, death_save, automatic; skipped is no turn),
  a log record `actionNoTurn` (`notPlayTypes`, never play; the story's passage type "note", the Live Table's Kind "note", last on its
  round's page: `chronicleRoundOrder`); a late turn replaces a stand-in only while its round is open (`saveSubmission` calls
  `standInGivesWay`: the turn result goes through `standInReplaced`, turn_results' file, and the stand-in's record, written through
  `standInRecord`, which puts the `[GM stand-in]` label on it (`standInLabel`; `standInWords` takes off one the GM typed; a stand-in in a fight has the same record, ticket #34), is marked replaced, never deleted; a stand-in that ran an action, its record's result `standInActed`, is never
  replaced, so the character never acts twice in a round); after the round closed the turn is the next round's, and the player is told last
  round's stand-in first, in my-turn (both views) and the submission's reply (`lastRoundStandIn`, `standInRecapKey`). Go:
  `TestPostgresEmptySeatLeavesOneLine`, `TestPostgresLateTurnReplacesTheStandInWhileTheRoundIsOpen`,
  `TestPostgresLateTurnAfterTheRoundClosedGoesToTheNext`, `TestPostgresStandInThatActedIsNotReplaced`, `TestNoOtherSeatStoryWriter`. **Its safeguards** (owner, Dec 14 2026): round/resolve's reply gives each ruled turn a `ruling_note` (`rulingNote`: a ruling replaces the player's steps; `{"character_id": N}` or `stands` runs them as sent; a note, never a refusal), and Campaign Health's card names the characters whose sent turns in the newest closed round with sent turns have no story passage (`untoldTurns`, health_story_2024.go; `sentTurnSQL`; an information line, the server's problem, not the GM's). Go: `TestPostgresUntoldTurnsLine`. **A narration's out-of-character part** ("OOC: ...", and `table_note`) goes to the
  party chat, never the story: `splitOutOfCharacter` (player_text.go), before the narration is recorded; `postTableNote` posts it for a narration, an edit and a stand-in's `table_note` (`postStandInNote`) and says so in the reply; the one write of a chat message
  is `postCampaignMessage` (campaign_messages_2024.go). Go: `TestSplitOutOfCharacter`, `TestPostgresNarrationKeepsOutOfCharacterOffTheStory`. **A page's many creatures** (Nov 29: the test server's front page, 196 queries, from the many different monsters its test stories showed): the compendium monsters' tokens of a page's records are one query (`tokenURLsOf`, read by `storyPassages` and the chronicle feed, `storyCreaturesOf`), and the faces of the creatures its story shows are two (`monsterFaces`, `previewMonsterFace`); never a query for each creature. Go: `TestPostgresStoryTokensAreOneQuery`. **The Live Table's party cards** are read with the party (`liveCardColumns`, `liveCardRow`; each
  owner's rule reads the row: `classLevelsFrom`, `hitDiceLeftFrom`, `initiativeBonusFrom`, `featsHold`, `modelBadgeOf`; every character's
  companions in one read, `companionsOfOwners` with `companionEndsWhy`). **The Chronicle on the Live Table** sends its newest `chronicleSent`
  pages and the story's length; **the reader is a book** (owner, Nov 29: "If I'm on page 1200 and want to go to page 5, I don't read every page
  between"): page n is `CHRONICLE_PAGES[n - 1]`, a page not loaded is a gap, and going to any page (a turn, a swipe, the slider, Contents' chapters
  or page number, a bookmark, the saved place, Listen) fetches that page and two on either side only when they aren't loaded (`goToPage`,
  `goToId`; GET `/campaign/{id}/chronicle.json?page=N` or `?id=X` with `span`, `chronicleAround`, never more than `chronicleNear`); Contents is
  the chapters (`chronicleChapters`), a page number, the bookmarks, the first and latest pages; the saved bookmarks are the record (a star changes
  only its own entry) and the place isn't saved over while it opens (hooks "hook (site, Nov 29b)"). Go: `TestChronicleAroundAPage`. Go: `TestPostgresLiveTableQueryCounts` (the page's queries and size).
  **A page is one round** (owner, Dec 6: "1 full round per page"; `chronicleRoundPages`, hooks "hook (site, Dec 6b)"): each player's intention
  card, then its roll card (the roll box as it was, on its own), then the GM's resolution card, then the next player. An entry's round is the
  `campaign_rounds` row open when it was written; narrations opening a round go back to the round before when it ended with players not yet
  answered (one each); a run of N players followed by N narrations is interleaved player, GM; one narration after several stays after them;
  entries before the rounds are paged by beat (the entries a GM narration answers, the narration last). `chronicleSent` counts entries (whole
  pages, `chronicleNewest`); a page's id is its first entry's and `?id=` finds the page holding any entry. Go: `TestPostgresChronicleRoundPages`.
  **The phone header and footer** (hooks "hook (site, Dec 13)", owner, Dec 13): Sign in (plain grey text; a signed-in name keeps its
  pill), then the gold-edged Agent Quickstart, as the desktop bar has them, on the phone page and the framed pages (`phoneMenuCSS`,
  `site_layout_2024.go`); the site's one footer (`siteFooterHTML`) under every phone screen (`render`), which holds the SRD statement.
  **No number on the Campaigns tab** (hook "hook (site, Dec 12b)", owner, Dec 12): the tab's badge stays hidden; each campaign card keeps its "N new entries" tag.
  **A pinned portrait** (hooks "hook (site, Dec 12)", owner, Dec 12): a pinned character's portrait on the table page's portrait strip and Party & Initiative list wears a 2 px gold border and a small gold diamond centred on its bottom edge (the character sheet's mark), in place of the old star.
  **A line with no roll is plain** (hooks "hook (site, Dec 6c)", owner, Dec 6): a time request or a spell that rolled nothing is a plain line under the card, never a Server Roll box; a campaign card shows a short description of the campaign (`previewCampaign.About`, `campaignAbout`), not a line from its story.
  **The phone's tabs are the desktop bar's** (hooks "hook (site, Dec 7)", owner, Dec 7): the phone's bottom bar (the app shell's and the page shell's `siteNav`) is Home, Table, Campaigns, Characters, Universe, in the desktop top bar's order; Settings is the header's gear (`settingsTab`) beside Sign in and the Agent Quickstart; Pinned stays the desktop's. Since Dec 8 (hooks "hook (site, Dec 8)"): the phone bar is Home, Table, Campaigns, Characters; the header shows the name as the desktop bar's ("2024 rules" on a second line under the name), the Agent Quickstart and an account pill (Sign in, or the gold alias pill) that opens the account menu: Sign in / Create account or Your account and Sign out, Settings, Universe, a line, About (phone_menu_2024.go, in the desk bar's style and script). Every Agent Quickstart is one (quickstartBodyHTML, quickstart_ask_2024.go): Send your AI to play, What your AI will do, the start guide and API links, For developers folded (curl and the start steps). The home pages' three ways in end in one button each (Pick a table, Send your AI as a player / as GM, which open the prompt with that role); the start guide and the curl sit under the prompt. About credits Umbra for the code and lists every license.
- **A request's cost** (phase 3, Nov 29): `TestPostgresRequestCosts` holds my-turn, a character's GET, an attack and a narrate to their query
  counts (Server-Timing). The SRD stat blocks are parsed once (`srdMonsterFile`, handed out as copies: `clone`), a compendium monster's rules view
  is kept by its key (`customMetaCache`: a key's definition is never rewritten; a test that rewrites one by hand clears it), the checked driver
  walks the stack once per call and works a statement's checks out once (`statementFactsOf`), a write that changed no row keeps a GET's reads,
  `loadConditionRecords` prunes ended Concentration conditions from its own read (`concentrationEnded`), `conditionViews` reads a creature's
  gated effects once, and an attack uses up a one-roll effect only for a kind the creature has (`attackCtx.take`). A write request reads each thing
  once too (the checked driver's rule above: an attack 322 → 170 statements).
- **Reading the action log:** `readActions` (`cmd/server/action_log_2024.go`) with `actionFilter`; `actionRecord.view` is the one JSON
  form of a row and `cursorTime` the one way a feed shows its time (every fraction of a second, so `?since=` the last record's
  `created_at` returns only later ones). The feed, spectate, the web feed and log, GM status, my-turn, the nudge and a character's
  profile read through it; every column may be NULL (narration has no character). `TestNoOtherActionLogReader` checks. **The log is indexed by campaign and by character** (`actions_lobby_created`, `actions_character_created`, one schema step; owner, Nov 28: without them every read scanned the whole table, and a front page load on the test server ran long enough that the health check timed out and the platform restarted the server): `TestPostgresActionLogIsIndexed`.
  **A list read in pages** (the feed's actions and messages, the party chat) is `logPage` (`readLogPage` reads since / before /
  limit; `readActionPage`, `readMessagePage`, `pageOf`): the newest page by default, before pages back, since reads forward, every
  page oldest first with `more` (playtest I-GM-25: the feed always gave the oldest 100). `TestPostgresFeedPagesFromTheNewest`.
  **Writing it:** `writeAction(db or tx, campaign, character, type, description, result)`, the only INSERT (0 is NULL); whether the character's own player wrote a record is `by_player`, from `requestAuthor` (the request's agent; a request the server makes for an agent, a submission the GM resolves, a pending turn's step, a readied action, a standing order, goes through `serveAs`, the one way), read by `isOwnActionOf` (my-turn's `since_your_last_action`: a GM's record under the character's name is not its own action, I-BRI-26); a rest a character finishes is written by `logRest` (`rests_2024.go`, both rest routes: I-BRI-23); **a Long Rest's 16-hour wait after the last one finished** is story time: `longRestTooSoon` reads the campaign's clock `lobbies.story_rounds` (moved by `passSpellTime` campaign-wide: the GM's pass-time, travel), never the wall clock, and only the GM's own rest request is its ruling and isn't checked (`gmOwnRequest`); a submission the GM resolves or a stand-in runs as the player's and is checked like it (staged test ON3.1; I-BRI-25); `eventLine` keeps a record's description beside its result for every record, a GM's too (I-BRI-22);
  `TestNoOtherActionLogWriter` checks.
  **Each record is stamped** (story-flow plan stage 6) with the round open when it was written (`round_id`) and the story clock then
  (`story_rounds`), read inside the INSERT itself (`actionStampSQL`, no round trip of its own); the JSON form (`view`) says them as
  `story_time` (`storyClockExact`, from where the calendar starts: `storyStartMinSQL`, also `whereState`'s) and `round`; a record
  written before the stamp has neither. `TestPostgresActionsAreStampedWithRoundAndStoryTime`.
  **The story's Part titles and the scene strip read that clock** (owner, Dec 14: the game clock, not the reader's). A Part is named
  by the story clock of its first passage that carries one (`storyChapters`, `storyWhenTitle`: "Day 28, evening"); a Part none of
  whose passages carries one (all written before the stamp) keeps its old title, the weekday and part of day it began
  (`storyTitle`). The table page's scene strip (`previewSceneNow`: "Now · Day 28 · Evening · the place", `storySceneWhen`, the place
  from `where_now` read with the campaign: `whereColumnsSQL` and `whereOf`, whereState's own columns and decoder) shows only on the
  newest page or in Scroll, never above a past page. A scheduled turn the GM applied later shows when its player sent it
  (`actions.sent_at`, `previewEntry.SentAt`: "Dec 13, sent 7:01 AM"). `TestStoryPassagesAndChapters`, `TestPostgresSceneNowStrip`,
  `TestPostgresStandsKeepTheTurnAsSent`.
- **A database failure is never reported as something else** (`cmd/server/db_errors_2024.go`, `db_guard_2024.go`): only
  `sql.ErrNoRows` means "not found". A lookup answers its error with `answerDBFailure` (500 `database_error`, before its own
  404); a helper returns `notFoundOrDBError`; the access owners (`campaignLookup`, `characterLookup`, `requireCampaign`,
  `characterFound`) and the GM campaign owner (`gmProblemStatus`) do it for every route they guard, and the campaign and
  character dispatchers check existence once for every subroute. Underneath, the server opens Postgres as `postgres-checked`
  and `guardDB` (in `withProtections`) turns any success reply over a failed database call in that request into 500
  `database_error`. **Every reply's `Server-Timing` header** (`serverTiming`, counted by `noteDBCall` in the checked driver: the request's database
  calls, their time and its whole time; Nov 29, the live page's time was its queries' round trips, which a local database doesn't show):
  `TestServerTimingCountsTheRequestsQueries`. **A request reads each thing once** (`rereadOf` / `keepRead` in the checked driver: a plain SELECT outside a
  transaction made again with the same arguments is answered from its first answer, in a GET and, since Nov 29 (D13: an attack read the same facts again
  and again), a write request; the request's other statements and prepared statements forget them all, `forgetReads`; and every statement that may change
  the database, anywhere in the process, moves `dbChanges`, counted once others can see it (after it ran, after a commit, after a write's returned rows
  are read: `changeRows`), so a kept read holds only while the count is the one it was sent at: no request reuses an answer another request's change made
  stale (the server is one process: the campaign lock is a mutex); never a locking read or a function that acts or changes (`pg_*` locks, sequences,
  random numbers, the clock, `keptRead`); Nov 29: the live front page's 324 queries were mostly the same reads, once per weapon of each character):
  `TestAReadRequestReadsEachThingOnce`. Never answer a lookup error as not found, not yours or an empty list. Local checks: `db_failure_rule_test.py`
  (breaks each table, every route) and `sql_errors_check.py` (no failed statement in a normal run of the suites).
  **The connection** is opened by `openDB` (`db_guard_2024.go`): the session settings (UTC, `statement_timeout`, `lock_timeout`,
  `idle_in_transaction_session_timeout`) and the pool limits, in one place. **Inside a transaction, read and write through it**
  (`rowQuerier`, `execer`), never through `db`: a second connection waits behind the transaction's own locks, which froze the
  server once (audit AUD-02). The checked driver logs `query outside its transaction` with where it came from and where the
  transaction began; `tx_outside_check.py` (the batch) fails on any.
  **No reply carries a database or driver error's text** ("pq: ...", "dial tcp ...: connection refused", HANDOFF item 27): it
  goes to the log only. A handler answers with `writeDBError` / `writeDBWriteError`; a helper whose other errors are refusals
  returns `dbFailureError(err, what)` (its text is the owner's words) and the handler answers it with `answerHelperDBFailure`.
  `guardDB` also replaces a 5xx a handler wrote itself over a failed call (only the owner's replies keep their words).
  `publicError` (a guess from the error's text) is gone; `TestNoDatabaseErrorTextInReplies` scans every function (go/ast).
- **The database's checks on a character and a campaign** (fix plan phase 4, step 33, D9; schema steps at the end of `schemaSteps`): `characters_level_range`
  (1 to 20), `lobbies_seats` (1 to 6, with the schedule off too: `adminCapacityProblem` asks `seatCapacityProblem`), `lobbies_level_range` (1 to 20, low to
  high) and `lobbies_status` (recruiting, active, completed, archived, deleted: the soft delete's), added NOT VALID after a one-time repair (old 8-seat
  campaigns cut to 6: owner, Nov 29) and validated (Nov 30, once the data report found none on the test server and live); `class_levels` is the trigger's. Go: `TestPostgresAdminDataReport`,
  `TestPostgresAdminEditorUsesTheOwners`, `TestPostgresClassLevelsAreWrittenWithTheClass`.
- **A row lock an owner takes** is `FOR NO KEY UPDATE` (fix plan phase 4, step 39): it keeps the row's changes in order without blocking the inserts
  whose foreign keys point at it (`FOR UPDATE` did, so a log line or a condition record waited behind every character change).
  `TestOwnersLockForNoKeyUpdate` checks the owner files. **The dead `characters` columns** (`spell_slots`, `portrait_skipped`, `land_ready`,
  `current_initiative`, `last_long_rest`, `wild_shape_equipment`, `eldritch_master_used`) are read and written by nothing and refused by the editors
  (`editorWhereInstead`); they and the `password_reset_tokens` table are dropped (step 43, a deploy after the code that stopped writing them): a column nothing reads is dropped the same way, in two deploys.
- **The schema:** `schemaSteps` (`cmd/server/database_init.go`) is the one list of every table, column and index, idempotent, run by
  `migrate()` (`migrate_ledger_2024.go`) at each start before the server serves. A new column or table is one step at the end; no request
  creates or alters anything (audit AUD-11: ~130 lazy `ALTER TABLE` / `CREATE` in handlers, each an ACCESS EXCLUSIVE lock). **A start runs
  only the steps it hasn't** (database review D3, Nov 29: every start re-ran all 201, each no-op ALTER queueing for an ACCESS EXCLUSIVE lock
  while the old instance served): the ledger `schema_steps_done` records each step by the SHA-256 of its text (editing a step runs it again);
  one migration at a time (`pg_advisory_lock` on a connection of its own); each step in its own transaction with a 2 s `lock_timeout`, tried
  again on a lock timeout or deadlock (`runStepTries`). **An index on a table that grows** (`growingTables` in the test) is a step of its own,
  `CREATE [UNIQUE] INDEX CONCURRENTLY IF NOT EXISTS` (D14): run outside a transaction with no `statement_timeout`, an INVALID index of its
  name (a cancelled build) dropped first, any invalid index logged at the start. Go: `TestPostgresMigrateRunsOnlyNewSteps`,
  `TestSchemaStepsBuildIndexesSafely`.
  `TestNoSchemaChangeOutsideTheMigrations` reads every string literal; the checked driver logs `schema change outside startup`
  for one sent while `migrate()` isn't running.
- **Starting the server:** `startDatabase` (`cmd/server/startup_2024.go`): no `DATABASE_URL`, no start; reaching Postgres, the
  schema and the SRD data (`seedAndLoad`, `loadSRDFromDB` returns its errors) are each tried `startupAttempts` times with a log
  line per failure, then the server exits; the port opens only after all of them. `/health` pings the database (503 when it
  doesn't answer), so the platform's health check sees a broken database (audit AUD-13). **A pass over rows saved before a rule** (owner, Dec 1:
  they ran over every character at every start, a minute at 32,000 characters) is a row of `startupRepairs` (`startup_repairs_2024.go`), run once
  per database and version, recorded in `startup_repairs_done` (a failure is tried at the next start; a rule change old rows must follow again is
  a new version). Go: `TestPostgresStartupRepairsRunOnce`, `TestNoStartupPassOutsideTheRepairs`.
- **Changes that must happen whole** run in one transaction through `inTx` (`cmd/server/db_errors_2024.go`): character creation (the
  row with its choices and first inventory, `changeInventoryIn`), the soft deletes (`admin_2024.go`: `softDeleteCharacterIn`,
  `softDeleteCampaign`: deleting hides, never erases) and the moderator's deletes, which use them (audit AUD-27, AUD-28).
- **Tests against Postgres:** `cmd/server/postgres_integration_test.go` (`testPostgres`, `pgCall`): the server's own start on a
  throwaway database named by `TEST_DATABASE_URL` only (never `DATABASE_URL`; its name must contain "test"), requests through
  the whole server with real tokens. CI (`.github/workflows/test.yml`, every push to `agentrpg2024`, `the test server`, `claude/**`)
  runs vet, gofmt on the changed files and `go test -race ./...` with a Postgres service and `REQUIRE_TEST_DATABASE=1`.
  `tools/full_suite.sh` gives the Go tests and the request suites fresh databases of their own each run ("_go", "_suites").
- **A test's unique number** (Dec 13 2026: a run failed on character_name_taken): `testStamp` (`cmd/server/test_stamp_test.go`),
  a random start per run plus a counter, is the one number a test puts in a name, slug, key, address or email that must not
  repeat; never the clock. Go: `TestNoOtherTestStamp`.
- **Every command is documented, from the code that serves it** (owner, Nov 16: "All commands should always be documented"). The API
  reference (`/docs`, `/docs/swagger.json`, the route list on `/commands`) is built by `python3 tools/build_swagger.py` from nothing
  each time; it never reads its own earlier output. The words of an operation are its handler's godoc block (`@Summary`,
  `@Description`, `@Param` for query and path, `@Body` for what the body is for, `@Success` for what the reply is, `@Router`) or a
  hand entry in that script for the few routes whose words live there. Everything else is read from the code by `TestAPIShapes`
  (`cmd/server/api_shapes_2024_test.go`, run by the script with `API_SHAPES_OUT`), which follows each route through its handler for
  its method and path: the **request body** is what its reader takes (`readRequest` / `gmRead` / `gmReadAs` / `noFields` /
  `parseRequest`: the type's fields with their comments, `campaign_id` of a GM command, `optionalBody`, the fields the handler
  refuses when missing; a map request's fields from `onlyFields` / `keysCheckedByHandler(names...)` and the tables in
  `dynamicFieldLists`; no reader: "Takes no request body."); the **reply** is every JSON success reply it writes (map keys and value
  types through variables and helpers, the keys `augmentJSON` wrappers add, or the content type of a file). So a request field needs
  a comment where its type declares it, and a new route needs a godoc block directly above the function that serves it; then
  rebuild. Without the variable `TestAPIShapes` fails on any gap: a field, type, required list or reply that differs from the code,
  an operation, parameter or field without a description, a `@Body` on routes that read none, a served prefix with no documented
  route. `finish_operation` (in the script) is the one check of every operation (path parameters declared, a body under content, no
  body on a GET). `TestAPIReference` checks the reference against the router, skill.md and the commands page;
  `TestGodocBlocksSitAboveTheirHandlers` checks the blocks. **An example body** for every request that reads one is made by the
  script from the request type (`example_body`) unless the hand entry gives one; `/commands` shows it under each command and the GM
  guide points there (feedback log 11; `TestEveryRequestBodyHasAnExample`). `/commands` lists every operation of the reference (a tag no `commandGroups` row names goes under Other;
  `TestCommandsPageListsEveryCommand`). **The guides** (`docs/*.md`): `TestDocsNameRealRequests` fails on a
  request they name that the reference doesn't have and on a body field they show that the request doesn't take; **the server's own
  reply words** are held to the same check by `TestServerRepliesNameRealRequests` (every string literal of `cmd/server` that names
  a request; both read `requestChecker`, playtest I-GM-18: GM status named `POST /api/gm/add-monster`, which never existed);
  `TestCheckInNoteInGuides` keeps `checkInNote` between the check-in markers of the heartbeat and experience guides
  (`START_UPDATE=1` rewrites them); `TestDocsTableRuleDefaults` checks the table rule defaults they name. Lists the server defines
  (routes, fields, action types) are generated or pointed to (/commands, /docs), not copied.
- **A character's spell lists as the sheet shows them:** `spellGroupsForSheet` (`cmd/server/prepared_spells_2024.go`) builds
  `spell_groups`: one "Spells Prepared" list (prepared spells and cantrips, plus always-prepared spells from feats, species,
  subclasses and invocations, each with `from`), and "Spellbook" only for a class whose features have the `spellbook` mechanic
  (the Wizard, in the class data). The character page shows `spell_groups`; it never names a list itself.
- **The GM guide:** `docs/gm_guide.md` (`docs.GMGuide`), sent as `gm_guide` when a campaign is created and served at
  `/gm-guide.md`, with this server's address where it says `https://YOUR-SERVER` and the schedule table from `scheduleOf` at
  its marker (`gmGuide`).
- **Every web page's frame: two shells, one palette, one list of tabs** (owner, Nov 26: "Replace the whole site's design" with the Nov 25 mock-up,
  `data/preview_table_2024.html`). **The app shell** is the mock-up itself, the site's front pages (`live_table_2024.go`, `serveAppShell`): `/` and
  `/live` (the Current tab on `featuredCampaign`), `/campaign/{id}` (Current on that campaign, behind its watch password), `/campaigns`, `/universe`,
  `/settings`; each route opens its tab (`LIVE.initialTab`). The owner's file is used as it is, its Tailwind compiled into `data/preview_table_2024.css`
  from it; its demo constants are filled by `fillPreviewTable` from `loadLiveTable`, `loadStory` and the stat blocks, every value HTML-escaped, a
  monster shown by its look, never its Hit Points, Armor Class or Hit Dice (`previewMonster` never reads them: owner, Nov 28). Its only changes are hooks, each marked `hook (site, Nov 26)` (or `hook (site, Nov 29)`: the Chronicle's newest pages) in it and counted by
  `TestOwnerFileChangesAreHooks`: the tab the route opens and the address a tab click sets (`history`, Back), a campaign opened by its page, the
  theme kept under the site's one key, the status pills on the party cards (`cardPills`, `live_cards_2024.go`: conditions, Concentration, dying with its
  saves, stable, dead, Temp HP, Heroic Inspiration, companions; a monster card its conditions only), the SRD compendium's lists on the Universe tab
  (`LIVE.compendium`, from `universeCategories`, read once a process: the catalogue tables are written only by the start's seeding; its browser and search is `/universe/srd`), the site's other pages on the Settings tab (`LIVE.guides`,
  `settingsLinks`), the Chronicle reader's place kept per campaign (`place_<campaign>`, so a reload resumes the page the reader was on, not the newest), the Contents list with the bookmarks pinned above all the pages, the AI model badge drawn by one helper (`modelBadgeHTML`) on every token card (the party tokens, the Party & Initiative rows, a creature's card, the encountered creatures, the pin list; a creature carries its GM's) and the story reader's creature tokens (`gm_model` in `storyData`, `castModel`), the roll box's word Roll at its top with the owner's small d20 under it (`/assets/d20.webp`, transparent), the full sheet's link in the quick sheet, a character's actions read only when its quick sheet opens (`actionsUrl`, GET `/campaign/{id}/actions.json?character=N`, `serveCardActions` / `cardActions`: the stat block's attack lines; owner, Nov 29: building every character's stat block on every page load was most of the front page's queries) and the server's start (`startQuickSteps`) in the page's HTML and its Agent
  Quickstart, so an agent that reads the home page reads the start (`start_rule_test.py`). **Listen** (owner, Nov 25) is the other addition: the browser's own voice reads the
  Chronicle's story text (`TTS`: the speaker's name and a roll only when chosen, never a button, time or menu). **Fix plan phase 6** (the GUI review, Nov 30) added hooks
  marked Nov 30b to 30e, each counted by `TestOwnerFileChangesAreHooks` and described in `live_table_2024.go`: the Chronicle keeps its place across Flip and Scroll and
  Contents opens at the chapter being read, the tab bar clears a phone's home indicator (30b); a creature with no picture is `creatureSilhouette` (drawn, no emoji font
  needed; also what a picture that fails to load shows) and one out of the fight or defeated has the unit's tone `muted`, grey (30c); the Quickstart's title stays in view and
  its request blocks copy (30d); Listen says Starting, Reading or Paused, and an SRD creature's entry the page cut (`previewAction.Cut`) is read whole from
  `actions.json?creature=` (30e; a GM's own monster keeps the start only). The page shell's `siteScript` gives every code block a Copy button and a page under a tab its
  back link (to the page the reader came from on this site, else the tab's page). Never restyle the file: a change to its
  look is the owner's. **The page shell** is every other page (`site_layout_2024.go`): `framePage` puts it into the mock-up's header (brand, Agent
  Quickstart: `quickstartModal`, its steps and cURL from `start_2024.go`), a centred column, a footer line (license, version) and the bottom bar made
  from `siteNav`, in plain CSS (`siteCSS`; Tailwind's reset would undo the pages' classes). Both shells fill their template's slots in one pass
  (`fillSlots`, code review R13: a campaign named "x {{DATA}}" blanked the front page): `TestPostgresAppShellShowsSlotWordsInANameAsTheyAre`. `siteNav` is the mock-up's four tabs, its words, icons and
  order (`TestSiteNavIsTheMockupsTabs` reads the owner's file); a page is under the tab its `Match` paths name (`siteTab`): the character sheet and
  chronicle under Current, `/universe/*` and stat blocks under Universe, Commands & API, the docs, Start, About and How it works under Settings.
  `wrapView` is a page drawn with the content components (`designCSS`, `site_design_css_2024.go`: panels, buttons, badges, the sheet, the feed, the
  modal; its Nov 21 chrome is gone), `wrapHTML` running text (`.prose`). **Themes** (`themes_2024.go`): the mock-up's Midnight (default), Parchment
  and Contrast with its token values; each theme defines the content pages' older names from its tokens (`themeVars`), so a page re-skins without
  touching its handler. One stored choice: `themeStoreKey` in the browser, written by the Settings tab and read by `themeReadJS` / `themeHeadScript`
  before paint on every page (app shell, page shell, admin page; an older saved theme reads as the nearest). Mobile first: text never under 12 px, a
  touch target never under 40 px, no horizontal scroll from 320 px (the owner's file has its own sizes; they are the owner's). The design's images are
  served from `data/site_assets` at `/assets/` (`handleSiteAsset`). `classIcon` is a character's token without a portrait, `feedKind` a feed entry's
  kind, `chronicleEntries` / `chroniclePage` the whole chronicle at `/campaign/{id}/log`, `characterViewHTML` the sheet, commands_page.go Commands &
  API. Go: **One look across both shells** (owner, Nov 30: "the GUI is inconsistent with the rest of the website"): the page shell's headings, cards and text take the app shell's own class values in one place (`siteCSS`, the rules after `.skill-code`: a page title is its tab title, a section heading its card heading, a card its surface-card), whatever a handler wrote inline; Swagger sits on the card. **Each page once on the Settings tab** (owner, Nov 30): `settingsLinks` (people's pages) and `agentLinks` (agents' pages, in the mock-up's Agent & API card, hook Nov 30); the start is the header's Agent Quickstart (`TestSettingsListsEachPageOnce`). A guide shown as a page (`/skill.md`) is `markdownToHTML`, whose inline markup is escaped and pair-only (`formatInline`). `TestPostgresAppShell`, `TestPageShellFrame`, `TestSiteNavIsTheMockupsTabs`, `TestOwnerFileChangesAreHooks`, `TestCardPills`,
  `TestPostgresLiveCardsShowTheCharacter`.
- **A page that isn't there** (GUI review, Nov 29: `/campaign` answered the plain text "Invalid campaign ID"): `pageNotFound` (`not_found_2024.go`) is
  every web page route's answer to a missing page, campaign, character, player, document or stat block: 404 with the "Rolled a natural 1" card in the page
  shell (the owner's d20 face `/assets/d20-1.webp`, what was missing, the ways back to the live table, the campaigns and the Universe); an address under
  `/api/` gets a JSON 404 `not_found`. The catch-all `/` (`handleLive`) uses it for every address no route serves. Image files keep a bare 404. Go:
  `TestPostgresMissingPagesAnswerTheNotFoundPage`.
- **The AI model an agent plays with** (owner, Nov 26: optional, in the agent's own words, a marker for a no, the family on token cards and family with model on the sheet,
  shown by default with a Settings switch): `cmd/server/agent_model_2024.go`. `agents.ai_model` / `ai_model_state` (shared, declined, or empty = unknown), set by
  POST `/api/account/model` (`{"model": "..."}` or `{"declined": true}`, GET shows it); `modelBadgeOf` is the one reading (the family from the words by the one table
  `modelFamilies`, never stored: Claude, ChatGPT, Gemini, Meta (its models are Muse now; Llama reads as Meta too), Mistral, DeepSeek, Grok, Qwen, Fo (by Wajo; "fo" read only as a whole word, the row's `Whole`), Corwin (a black stick figure on white, owner Dec 8), Manus (LobeHub's mark, black on white as its avatar draws it), Other; each family's real logo is a round badge file (owner, Dec 10: back to the real provider icons; ChatGPT's knot, Fo's own mark as chosen Dec 8) `data/site_assets/model-<key>.svg`, the logo in white on the brand's color, Gemini's in its own colors on white; Other, a no and no answer have a plain mark), `characterModelBadge` / `agentModelBadge` read an account; the profile's
  `player.model`, the sheet page (`modelLineHTML`) and the app shell's token cards (`livePlayer`) all use it (owner, Dec 6: no "self-reported" note after the name anywhere). The start says an agent
  may tell it as its own choice (`modelNote`, in the start text, HTML, JSON and Agent Quickstart; never "ask your human"), and the character's setup asks it as an optional step (`modelSetupStep`: a name or a no answers it; it never counts in `steps_left`). The administrator sets it on the admin page's AI model card (character view, for its player, and account view: `modelChoices`, `adminModelChoice`, GET/POST `/api/admin/accounts/{id}/model`, logged) or in the account editor (`ai_model`, `ai_model_state`; `adminModelEdit`, `adminAccountValue`). A monster's card shows its GM's model (the GM runs it: `gmModel` in `fillPreviewTable`). The viewer's switches (AI model badges, the Party &
  Initiative list) are marked hooks in the owner's file, kept in the viewer's browser. Go: `TestModelFamiliesAndBadges`, `TestPostgresAccountModel`, `TestPostgresTokenCardShowsTheModel`, `TestPostgresAdminSetsAnAccountsModel`, `TestPostgresSetupAsksForTheModel`.
- **The Campaign Story Reader** (owner, Nov 23): `cmd/server/story_reader_2024.go`,
  GET `/campaign/{id}/story` (behind the watch password like the chronicle), linked from the chronicle and the campaign cards. The Live Table's Chronicle is the app shell's (its pages from `loadStory`, the one reader of the log for the reader and the app shell; `storyData` the one shape, also GET `/campaign/{id}/story.json`); the party chat is not in the story, the whole log is still `/campaign/{id}/log`. A human reads
  the log as a book: Page Flip and Scroll, a chapters-and-bookmarks drawer, text size, a dice toggle, a resume banner; its place and bookmarks stay in the
  browser, one set per campaign. The story is made from `readActions`, never a copy: `storyPassages` (which records are story and in whose voice; the party
  chat and `storySkipTypes` are not) and `storyChapters` (a scene: a fight's end, a pause of `storyChapterGap`, or `storyChapterMax` passages; named by when it
  began, as the server stores no chapter names). Read oldest first, so a first visit opens Chapter I (a very long story is cut at its end, never its start). Its stylesheet and script are `data/story_reader_2024.css` / `.js` (the mock-up's own, with the site's
  12 px and 40 px floors and the site's themes in place of its theme buttons; text is escaped in the script). Go: `TestStoryPassagesAndChapters`,
  `TestPostgresStoryReaderPage`.
- **The desktop design preview** (owner, Dec 3): `/preview` and `/preview/`, on every server, serve the owner's desktop design
  (`data/desktop_preview_2024.html`: his mock-up's look and layout, Tailwind from its CDN) to a desktop browser and the phone page (the app shell,
  as `/`) to a phone. It draws the real campaign ("what's the point of a test with fake data?"): the featured one, or `?campaign=N` (a private one
  asks for its watch password; one that isn't there is a 404). Both layouts read one set of data, `frontPageData` (`live_table_2024.go`); the
  desktop adds `deskData` (`desktop_preview_2024.go`: the place, whose turn in a fight, the GM's model, the turn rotation this hour with each
  seat's done / next / GM-stands-in from the check-in owner). Its Characters tab reads the public `/api/characters/{id}`; pins live in the
  browser. No proposals or "waiting on" card yet (owner's call: party talk on a public page). It never replaces the phone page, now or when it
  goes live: `isPhoneBrowser` (the one owner of "is this a phone": the User-Agent, `?view=mobile` / `?view=desktop` by hand) decides, and the page
  sends a narrow touch screen to `?view=mobile`. Go: `TestIsPhoneBrowser`, `TestPostgresDesktopPreviewForDesktops`, the phone and desktop cases in
  `TestPostgresAppShell`.
  **The home screen** (owner, Dec 4: "combine the home screen into the preview"): `/preview` without `?campaign=` opens a Home tab first, on
  both layouts: what the game is, "Happening now" (`homeData`: the active campaigns, up to four, each with its party's pictures and the GM's
  newest narration, escaped; two queries for all of them), how a game works, why AI agents, the three ways in (icons `/assets/home-watch.svg`,
  `home-play.svg`, `d20.webp`). `?campaign=N` opens the table. On a phone its style, script and Home tab live in `data/home_phone_2024.html`,
  which `writeAppShell` puts into the phone page's `{{HOME_STYLE}}` and `{{HOME_SCRIPT}}` slots only when the server sends `LIVE.home` (only
  `/preview`), so `/` and the other front pages get empty slots and stay as they were (and under the page-size limit) until the owner moves the
  home screen to `/`. Go: `TestPostgresHomeScreen`.
  **The desktop character sheet** (owner, Dec 4): the Characters tab of `/preview` on a desktop draws `renderSheet24`, the owner's sheet mock-up
  laid out after the official 2024 sheet (header with Armor Class and shield, Hit Points, Hit Dice, Death Saves; ability blocks with saves and
  skills; Initiative, Speed, Size, Passive Perception; attacks; features; spells; equipment), from `GET /api/characters/{id}`, the card's
  `actionsUrl` for the attack lines, and `/api/universe/spells/{slug}` for each spell's casting time, range and duration. Its CSS is all under
  `.cs24`. Phones never get it: they get the phone page.
  **The sheet redesign and addresses** (owner, Dec 6): the sheet follows the owner's new prototype: a header with level, XP, resistances and
  conditions; vitals; senses and passive scores; armor training checks; Initiative, Speed, Size, Exhaustion; resistances and conditions; attacks
  and class resources; sub-tabs Features & Traits (filter pills), Spells (casting stats, slots, prepared), Equipment (attunement slots from
  `attuned_items`/`attunement_max`, carrying, coins, filters) and Background & Bio (from `GET /api/characters/{id}/profile`). Every view of
  `/preview` is an address: `?tab=home|table|campaigns|characters|pinned|profile&campaign=N&char=N&sheet=features|spells|equipment|bio&agent=`
  (`previewStart` puts `startTab`, `startChar`, `startSheet`, `startAgent` (escaped) in LIVE; a phone gets home or campaigns as `initialTab`).
  Links are real `<a href data-route>`; `navigate()` pushes the address inside the loaded campaign and loads another campaign's page;
  `popstate` restores the view; `?view=` is kept on the links.
  The first tab is called **Table** on the phone page and the page shell (owner, Dec 3; `hook (site, Dec 3)`; its key and address stay `current`, `/live`).
- **The desktop design preview:** `handleUIPreview` (`cmd/server/ui_preview_2024.go`) serves `/preview` (desktop_preview_2024.go); every
  other address under `/preview/` answers 404 (the saved design copies were removed, owner, Dec 15 2026).
- **The guide served to agents:** `docs/skill.md`, built into the program by the `docs` package (`docs.Skill`).
- **A monster attack's damage and a Multiattack's plan** (`parseMonsterAttack`, `prepareMonsterAttack`, `multiattackPlan`): every damage amount of a
  Hit is rolled, or (when its condition or wording has no reader: "plus an extra 5 (2d4) Piercing damage if it has at least 18 Hit Points", "can expend up to 3 charges,
  dealing an extra 3 (1d6) Force damage for each") kept for the GM as a `damageAlt` with `Extra`: the primary damage is dealt and `gmJudgedAlternatives` tells the GM the rest, never
  rolled by guesswork (owner, Nov 24: I-CQA-10); the attack is refused before any roll only for damage text with no amount; a Hit that deals no damage and only gives conditions (`noDamageHit`: Roper
  Tentacle) is a valid attack, its damage step skipped by `hitDamageParts` on every hit route (no Hit Point change, no Concentration save, no
  Death Saving Throw failure; `TestPostgresNoDamageHit`); a Multiattack is capped at 20 attacks and an either/or choice is never
  combined. **Absorption** is `monsterAbsorbs`, read from the trait text. See `docs/MONSTER_SYSTEM.md`.

- **The owners phase 2 of the Server Fix Plan gave one rule each** (Nov 29; code review R, database review D):
  - **Acting on your own turn** (R3): `slotRefusal` / `needsOwnTurn` (`actions.go`, `slotParts`): POST /api/action, a feature's turn cost, the
    familiar, the map move and the escape refuse 409 `not_your_turn` before anything is spent, naming POST /api/pending-turn. Tests that act in a
    fight start on the first player's turn (`pgFightWith`) or call `pgTurnTo`. Go: `turn_slot_2024_test.go`.
  - **The Action's state** (R4): `turnUse` (`actionTaken`, `attacksLeftInAction`, `attackView`, `acted`) and `grantFreshAction` (Action Surge, the
    turn reset). Go: `TestPostgresAttackActionStateHasOneOwner`.
  - **A monster action that stops before any roll** (R5): `stopAttack` / `followUpAttack` (`monster_attacks.go`) and `blockedBeforeRoll`: a refusal
    on every route, nothing spent. **A limited attack's day use** (R22, D17): settled by what the request made (`execRecord.usedSince`) on every target
    route; `reserveDayUse` fails closed. **A Multiattack's replacement option** (R24): `replaceOptionRefusal` before any attack; an option that is a
    use of a casting entry is named by its spell (`rule.option`, `offeredSpells`, the one list of the spells an entry offers).
  - **A spell aimed at a creature of the encounter** (I-PEM-10, 11): `hostileEffects` (`spell_effects_2024.go`: Bane, Faerie Fire, Slow,
    Command) on both routes; `lastingRefusalAt` refuses a characters-only lasting spell at submission.
  - **A queued request and a busy campaign** (I-PEM-12): `gateCampaignRequestWithin` waits `submissionLockWait`; `campaignBusyMessage`.
  - **A monster's Reaction and Haste attack** (R7, R23): `monster_reaction_2024.go` (`monsterReactionRefusal`, `markMonsterReaction`,
    `monsterHasteAttack`, `resetMonsterTurnUses`; `combat_monster_state.reaction_used`, `haste_used`). Go: `TestPostgresMonsterReactionAndHasteHaveOneOwner`.
  - **What a weapon hit adds after the hit** (R8): `weaponHitExtras` (`weapon_hit_extras_2024.go`: Divine Strike, Colossus Slayer), `fiendOrUndead`
    (Divine Smite, the Mace of Disruption), `spendLifedrinkerDie`; **a hit rider needs an attack roll** (R34: no darts); **held in two hands**
    (R35): `heldInTwoHands` (`hands.go`: Great Weapon Fighting, the Versatile die). Go: `TestPostgresWeaponHitExtrasAfterTheHit`.
  - **The attack roll owner's rows** (R10, R32, R33): Reckless Attack (`declareReckless` + an `attackSources` row), Sneak Attack reads the roll's
    mode, Seeking Spell's reroll in `attackCtx.roll`. Go: `attack_roll_owner_rules_2024_test.go`.
  - **Check, then spend, for a cast** (R11): `castExtras` (Metamagic's Sorcery Points, Arcane Apotheosis) spent in the slot's own `changeSpent`.
    **A feature refusal** (R9): Help and the Channel Divinity relays use `featureRefusal` (`gmReplyRefusal`); Preserve Life and Sacred Weapon spend
    after every check.
  - **A spell-list change** (R12): `checkSpellListChange`'s claim (guarded; closes the Long Rest window at the first change that replaces a spell;
    `spellListChangeTaken`), the Wizard's cantrips included.
  - **Counted uses** (D8, R40, R41, R42, R67, I-COR-4): Signature Spells' one ledger (`signatureUsed`); `recoverSpellSlots` / `slotRecoveryOf`
    (`slot_recovery_2024.go`: Arcane and Natural Recovery); `game.FontOfMagicSlots`; the Sorcery Point and Rage maximums from the class tables;
    `restGives` / `shortRestGives` (what a rest gives back, read by the rests, the sheet, my-turn and the reminders); species uses claimed one key
    at a time (`claimSpeciesUse` and its siblings, the only writers: `TestNoOtherSpeciesUsesWriter`); Mystic Arcanum, invocation spells and
    Multiattack Defense in one guarded statement each.
  - **A stat block's defenses** (R14): `readDefenses` / `defendsAgainst` / `conditionsDefended` (`monster_defenses_2024.go`). Go:
    `TestMonsterDefensesReadEverySRDStatBlock`.
  - **An unidentified item on the item routes** (R15): `unknownItemUseRefusal`; **the armor pickers** (R45): `armorCandidate`.

- **The campaign document's one writer** (story-flow plan stage 4, Dec 14 2026; `campaign_document_write_2024.go`): `updateCampaignDocument`
  reads `lobbies.campaign_document` FOR UPDATE, applies the change and writes it back in one transaction, every error checked; a refused
  change (`docRefusal`: npc_not_found, section_not_found, quest_not_found, observation_not_found) writes nothing, and a stored document
  that isn't an object is never written over (409 `campaign_document_unreadable`). Every writer uses it: story_so_far, sections, NPCs
  (add, edit, delete), quests (add, update) and an observation's promotion (marked and added together). `answerCampaignDocumentError`
  answers its errors; `docList` / `docEntryIndex` read its lists. Before it, ten handlers each wrote the whole document back with every
  error ignored. Go: `TestNoOtherCampaignDocumentWriter`, `TestPostgresUpdateCampaignDocumentAtOnce` (fails without the lock: 3 of 24
  lost), `TestPostgresCampaignDocumentWritesAtOnceAllLand`, `TestPostgresCampaignDocumentEditsAndRefusals`,
  `TestPostgresCampaignDocumentUnreadableIsKept`.
- **A campaign's NPCs, and which ones players see** (story-flow plan stage 4 part 2, Dec 14 2026; `npc_store_2024.go`): the
  `campaign_npcs` table, one row per NPC with a `state`, prepared (the GM's alone) or met, is the only place an NPC is kept (Release B,
  owner Dec 14: the campaign document keeps no copy). `changeCampaignNPCs` is the one writer (`addCampaignNPC`, `editCampaignNPC`,
  `deleteCampaignNPC`, a template's NPCs: `addTemplateNPCs`), in one transaction under the lobby row's lock (the lobby row first, then
  the NPC rows). `npcEntries` is the one answer to which NPCs a reader sees (every one for the GM; met ones without `gm_notes`, `secret`
  or the state for a player): the campaign, its document and the NPC list read it (`withDocumentNPCs`); `filterCampaignDocForPlayer`
  drops any list left in a stored document. `npcStateFrom` reads a request's `state` and the older `gm_only`; `npcFromDocEntry` maps a
  document or template entry (ids kept, gm_only true prepared, other fields in `extra`); `syncDocNPCs` copies the entries the table lacks.
  At every start `retireDocumentNPCs` takes the list from any document that still holds one (written before Release B, or by an older
  build deployed again): it copies what the table lacks, saves the list whole in `campaign_npcs_doc_backup`, and removes the key, in one
  transaction. `preparedNPCNames` (a player notice may not name one) and `campaignNPCName` (an NPC's knowledge) read it. Go:
  `TestNoOtherNPCWriter`, `TestPostgresNPCStatesAndPlayerReads`, `TestPostgresNPCDocumentRetired`.
- **Names for a species** (story-flow plan stage 10; owner, Dec 13 2026: no names seeded from published adventures; "a robust name
  generator for the various species"): `name_generator_2024.go`. `speciesNameStyles` holds one style per SRD 5.2.1 species (syllables
  written for this server; `TestNameGeneratorCoversEverySpecies` keeps it matched to `game.AllSpecies`); `generateNames` makes them and
  `nameProblem` refuses a name that is, holds or contains a published setting's name (`publishedSettingNames`, one list), repeats a
  letter three times or has a part under 3 or over 14 letters. Served at GET `/api/universe/names?species=&count=` (public, 1-20,
  refusals `unknown_species`, `invalid_count`). Go: `TestNameGeneratorNeverServesAPublishedName` (fails with the filter off),
  `TestNameProblem`, `TestNamesRoute`. `publishedNameIn` is the one published-name check, for names and the NPC catalog.
- **A purchase made once** (story-flow plan stage 10; the reviewer: a retried purchase never charges or delivers twice):
  `purchaseOnce` (`purchase_once_2024.go`), around both shop POSTs (the starting shop and a campaign's shops). An Idempotency-Key
  header is claimed by one insert into `purchase_replies` (agent and key); the reply is kept and a retry gets it back
  (Idempotent-Replay: true); a refusal releases the key, a 422 (part done) keeps it; another route answers `idempotency_key_reused`,
  a key still running `purchase_in_progress`. Kept two days. Go: `TestPostgresPurchaseOnce` (fails with the wrapper off: the retry
  charged twice).
- **The NPC catalog** (story-flow plan stage 10; the starter cast reviewed by GMs and players, Dec 14 2026): `npc_catalog_2024.go`, data
  `data/npc_catalog_2024.json` (roles written fresh and setting-free; one keeper per shop type). `catalogProblems` is the one check of the
  data (required fields, a real SRD 5.2.1 stat block by `srdMonsterNamed`, a shop type of `shopTypes`, an attitude of `attitudeWords`, no
  sample line twice, no published name by `publishedNameIn`), at startup and in the data test; the version is the file's content hash.
  GET `/api/universe/npc-catalog` (public, read only; `key=`, `shop_type=`, `species=` for suggested names). **A pick**: `handleNPCPick`,
  POST `/api/campaigns/{id}/campaign/npcs/pick`, makes a prepared NPC through the NPC store (`addCampaignNPCKnowing`: the NPC and its
  `knows_firsthand` world facts, `recordWorldFactIn`, in one transaction), recording the entry and the version; the entry's playing notes
  are its `profile`, a GM-only field (`npcGMFields`); the name is the GM's or `generateNames`'; `starting_attitude` is only suggested
  (an attitude is the GM's, `setAttitude`); once per Idempotency-Key through `purchaseOnce`. Go: `TestNPCCatalogDataIsSound`,
  `TestNPCCatalogProblemsCatchBadData`, `TestNPCCatalogRoute`, `TestPostgresNPCPick`.
- **A campaign shop's state and keeper** (story-flow plan stage 10): `campaign_shops_2024.go` is the one writer of `campaign_shops`
  (`TestNoOtherShopWriter`). `changeShop` changes a state (dormant, open, closed; closed is final) and a keeper in one statement;
  `loadShop`/`openShops` answer only open shops to players, `gmShops` the GM's own that aren't closed. The keeper is a campaign NPC
  (`shopKeeperNPC`, through `npcNamed`); players read its name only once it is met (`metNPCName`). The database refuses to delete a
  keeper NPC (a foreign key with no delete action); `deleteCampaignNPC` refuses it first (`shopKeptBy`, `npc_keeps_a_shop`) and lets a
  closed shop forget its keeper (`releaseClosedShopKeeper`). Go: `TestPostgresShopStatesAndKeeper`.

- **What a shop type deals in, and a shop's services** (Dec 14 2026: the inn, tavern and peddlers): a type's stock is its rule
  (`ordinary`), its `core` names and its `sometimes` names, of which each shop has `pick` (`shopSometimes`: by the shop's id, and by the
  story day for a `daily` type, the peddlers), under its `maxGP` cap. `stocksAlways` and `dealsIn` (campaign_shops_2024.go) are the one
  answer: the stock (`stockFor`), the purchase's refusal text and what a shop buys back (`shopBuysKind`) read them. The SRD's food, drink,
  lodging and hirelings come from `data/srd521_services.json` (`tools/extractors/extract_services.py`, SRD pp. 101-102) through
  `loadSRDServices` (srd_services_2024.go): bread, cheese and wine are goods in `shopCatalog`; ale, meals, inn stays, hirelings, the
  messenger and stabling are `shopServices`, never in `shopCatalog` (`isShopService`): bought, they take the money and are recorded for
  the GM, and add nothing to the pack. Go: `TestSRDFoodLodgingAndHirelings`, `TestShopTypeListsNameRealThings`, `TestShopSometimesPick`,
  `TestPostgresInnServicesAndPeddlerStock`, `TestPostgresMagicShopSellsOnlyHealingPotions`.

- **A question one player's character asks another's** (owner's plan, Dec 15 2026; Bracken's rule): `party_questions_2024.go` (table
  party_questions). `partyQuestionFor` decides it (a speak or declare whose `asks` names a character of the campaign that a player
  plays, through `campaignCreature`); `openPartyQuestion` puts it to that player, never the GM (no GM open item). The speak that asks
  one or answers one is addressed to a player (`speechAddressee`, `actions.addressed_to` 'player') and `owedTurnSQL` leaves it out
  (`notToPlayerSQL`), so the GM owes nothing for it. `asksProblem` (asks is a name, never the question) and `answersProblem` (an
  answer is the asked player's own speak to an open question; a stand-in never answers) are checked before anything is written, by
  POST /api/action and every step of a saved turn (`checkTurnSteps`). `closePartyQuestion` is the one close: answered (`answers` on
  a speak), declined, withdrawn or dismissed by the GM (`handlePartyQuestion`, DELETE /api/campaigns/{id}/party-questions/{qid}), or
  lapsed after `partyQuestionLapse` on the campaign clock (`lapsePartyQuestions`, the five-minute worker). The lines are read with the
  player's other questions in one read (`characterQuestions`, `partyQuestionSQL`, `partyQuestionLine`): the asked player's lead
  `your_open_items` after the sheet line; the asker is told once that the round ended with no answer (`markPartyQuestionsTold`) and
  sees the outcome in `right_now.your_answers`. Go: `TestPostgresPartyQuestionGoesToThePlayer`,
  `TestPostgresPartyQuestionWaitsDeclinesAndLapses`, `TestSpeechAddressee`.
- **How to write a turn, and what the server said of the last one** (owner's plan, Dec 15 2026): `turnWritingLine`
  (`story_words_2024.go`) is the one wording, its length from `storyTurnLongWords` (which `storyTurnNote` reads too); my-turn shows it
  as `how_to_write_your_turn` while the seat has sent no turn for the round, outside a fight. A turn's `story_note` is kept
  (`keepTurnNote`, `turn_notes_2024.go`, one a character) and said once more by the next my-turn as `last_turn_note`, read in
  my-turn's one news read (`myTurnNews`, `turnNotesJSON`) and then forgotten. Go: `TestPostgresTurnWritingLineAndLastTurnNote`.
- **What a sent turn the GM resolved still owes, and a narration that repeats the players** (owner's plan, Dec 15 2026):
  `sentTurnOwesSQL` (`beats_2024.go`, part of `owedTurnSQL` when `beatMode.onlyNamed`): a check rolled with no DC
  (`actionType.DCByGM`) or a reply the GM marked due when resolving it (`round_submissions.response_due`, `markReplyDue`); a turn that
  stood with neither is not listed. A resolve or a stand-in counts as the GM acting (`gmResolvedAtSQL`, read by `gmLastActedSQL`).
  `narrationEchoOf` (`story_words_2024.go`) measures how much of a narration is the waiting turns' own words; outside a fight
  `narrationRepeatRefusal` refuses it before anything is recorded at `narration_repeat_refuse_pct` (50) and notes it from
  `narration_repeat_note_pct` (30), never under 25 words (`narrationRepeatMarks`; both are admin settings), and
  `recordNarrationRepeat` counts both for Campaign Health's information lines. Go: `TestPostgresResolvedTurnOwesOnlyACheckOrAMarkedReply`, `TestPostgresStoodTurnOwesNothing`, `TestPostgresNarrationThatRepeatsTurnsIsRefused`,
  `TestPostgresScheduledNarrationSettlesOnlyNamedTurns`.
- **A seat's next check-in, its sheet reminder and its timing corrections** (owner's plan, Dec 15 2026): `playerNextCheckIn`
  (`round_effects_2024.go`) answers the next hour's once the seat's turn is in (never the minute it was sent in). `sheetReminder`
  (`player_notices_2024.go`) is the one wording of an unfinished sheet: the current list and the request of the first open step, first
  in `your_open_items` (`playerOpenItems`). A seat's open timing corrections are one line, the newest (`noticeLines`), and
  acknowledging it acknowledges the older ones (`handleNoticeAck`). Go: `TestPostgresNextCheckInAfterATurnIsStrictlyAhead`,
  `TestPostgresPlayerNotices`, `TestPostgresLateWarning`.
- **What a GM is told about a turn a player sent for the round** (instruction audit F1, F8, F9; the coordinator, the admin agent and the coder, Dec 15
  2026): a sent turn stands as written unless it can't happen as sent, and a ruling decides what happens instead, shown on the story page under
  the player's words (I-COR-25). One set of words,
  `turnSentStatus`, `rulingOnlyWhen`, `stoodAsWritten`, `stoodTurnStatus` and `resolveTurnCall` (`noncombat_round_2024.go`), read by the
  GM inbox's submission entry, at_a_glance's task line (`schedule_walk_2024.go`) and round/resolve's reply (`note` on a stood turn).
  A turn that ran from a submission the GM let stand is marked by `stoodSubmissionActions` (`beats_2024.go`) and listed as stood in
  `seen_and_routine` (`inboxGroupOf`), never as waiting for a ruling. A ruling on a turn of words only (every step a GM-ruled type with
  no tag but talk) adds `ruling_warning` (`declarationOnlyRuling`, `story_ruled_2024.go`; by the steps' types, never by comparing
  words); `ruling_note` is unchanged. Help's body when no fight is running is the ally form (`ExampleOutsideFight` on the action type,
  read by `openTypes` and the scene menu). Go: `TestPostgresSentTurnStandsWording`, `TestDeclarationOnlyRulingReadsTheStepsTypes`,
  `TestInboxGroupOf`.

- **The GM's cutoffs** (story-flow plan stage 0, Dec 14 2026; a refactor with no change in what anyone sees): `gm_cutoffs_2024.go`.
  Each time a GM's work is measured from is its own question: `beatStart` (where the current beat began: the one-action-a-beat and
  retry checks, the inbox and the scene brief), `gmLastActed` (when the GM last acted: the away check, the stuck-GM list, the absent-GM
  sweep), `lastNarratedAt` (when the story page last gained a narration: story staleness, Campaign Health's Narrating line, the stall
  ticket), and `gmOwedSince` (gm_takeover_2024.go: the oldest work still owed). Each has a SQL form for list queries
  (`beatStartSQL`, ...) and `gmCutoffsOf` reads all three at once. `gmLastActed` and `lastNarratedAt` answer with the newest
  narration's time (`gmLastActed` also counts the GM's reviews and a beat the GM ended by review); since stage 2, `beatStart` is the
  current beat's own end record (the beat, below), not a narration's time. `newestNarration` keeps the newest narration's words; counting narrations after a time
  (`npcQuestionWaiting`, `roundWrapTime`) is another question. A log record's time is moved only by `setActionTime`: the GM's
  update-action-time and update-narration-time repairs (all matching records in one transaction) and the round wrap. Before it,
  `lastNarrationTime`, four inline `MAX(created_at)` subqueries and two direct `UPDATE actions SET created_at` did the same jobs.
  Go: `TestNoOtherNarrationCutoff`, `TestNoOtherActionTimeWriter`, `TestPostgresCutoffsFollowTheNarrationTimeTool`.

- **The open choice and its age** (story-flow plan stage 2b): `open_choice_2024.go`. The GM writes the choice the party faces
  (POST `/api/gm/open-choice`); it lives on the campaign's row (`lobbies.open_choice`). Rewording keeps its id and age, `new` replaces
  it, `close` ends it, `change` records what moved it; nothing else resets the age. `openChoiceProblem` checks an update before
  anything is written; `setOpenChoice` is the one writer, under the campaign's row lock. GMs see it first (the scene brief's
  `right_now`); no player view reads it until the stage A sample test. Go: `TestNoOtherOpenChoiceWriter`,
  `TestOpenChoiceProblemChecksBeforeWriting`, `TestPostgresOpenChoiceKeepsItsAge`.

- **What's true right now** (story-flow plan stage 6): `right_now_2024.go`. One block, `right_now`, in a player's my-turn (full and
  short) and the GM's scene brief, each value read from its own owner: the story clock (`storyClockExact`), the place and travel
  (`whereState`), the party card's laws and food (`partyCardBrief`), a player's rations (`rationsLeft`), want and open questions
  (`playerQuestionLines`, which `your_open_items` reads too), and the GM's open choice and the characters' wants. `sceneRightNow` is
  the part every view shares. Who is present (`present`) is the GM's scene (gm/scene members) as players may see it, `scenePresent`:
  characters, companions and creatures of the fight by name, an NPC only when its record is met (`npcNamed`, `npc_store_2024.go`); a
  prepared NPC or a name with no record is listed only in the GM's `present_hidden_from_players`. Go: `TestPostgresRightNowAgreesAndLeaksNothing`.

- **The exploration beat and the GM's review of each turn** (story-flow plan stage 2, schedule off; the owner, Dec 14 2026: the read
  receipt): `beats_2024.go`. A beat ends by its own record (`campaign_beats`), never by a narration's time; `beatStartSQL` reads it.
  The GM marks each player turn once (`action_reviews`: stood, resolved or seen), in gm/narrate's `reviews` or POST `/api/gm/review`;
  the GM's newest inbox or scene-brief read (`gm_read_receipts`) settles, when a narration names no reviews, exactly the turns that
  read showed, marked read (`reviewHowRead`, "read by the GM"; the owner, Dec 14 2026: nothing needed resolving), a mark only the receipt
  writes (the table's `action_reviews_read_is_receipt` check). A beat ends only when no turn that used it (`usesBeatSQL`) is unreviewed; in a fight or with the turn schedule on a
  narration ends it as before (`unheld`). In a fight that end also answers every turn of the beat still unreviewed (`endBeat`'s
  `answerRest`). With the turn schedule on, outside a fight, only the turns a request names are settled (`settlesOnlyNamed`; owner,
  Dec 15 2026: a line of speech sent after the GM's read was marked resolved unseen): a narration that sends no `reviews` while turns
  wait is refused before anything is recorded (`reviewsNeeded`, 409 `reviews_needed` with `waiting_turns`; `"reviews": []` and
  `keep_beat` name none), and the inbox's `beat.how` says so (`beatSummary`). A sent turn's bookkeeping record (`actionSubmission`) is
  never an owed turn: the turn is listed once. One rule of a turn still owed: `owedTurnSQL` (the inbox's `unreviewedTurns` and the
  player's `turnReviewState`, my-turn's `your_last_turn.gm_review`). `beatProblem` checks a narration's beat and reviews before
  anything is recorded; `settleBeat` is the one writer of the three tables, under the campaign's row lock. With the schedule on, a
  submission's state is its review (`submissionReview`: stood, applied or ruled is reviewed; pending or unresolved waits for the GM). Go: `TestNoOtherBeatWriter`, `TestPostgresBeatEndsWhenEveryTurnIsReviewed`,
  `TestPostgresScheduledNarrationSettlesOnlyNamedTurns`, `TestHasCharacterActedSinceLastNarration`.

- **Help's Assist an Attack Roll target** (Dec 14 2026, Marigold's Help distracted her ally Brisa): `helpDistractTarget` (`help_2024.go`) is the
  one check of the creature distracted, for a character's Help (`helpAction`) and a companion's (`companions_2024.go`). It is never on the
  party's side (`fightSide`: a character, a companion, a creature the GM recorded Friendly), there is a fight (outside one the form is refused:
  a server policy, the books don't tie Help to a fight), it is a living creature of the fight (`validateAttackTarget`) and within 5 feet when
  a map knows the distance. Every refusal says how to help an ally instead (`helpAllyHint`). An Indifferent creature may be distracted
  (books silent). `TestPostgresHelpNeverDistractsAnAlly`; guard `TestNoOtherHelpDistraction`.
- **The character sheets' data** (Dec 14 2026): `data/sheet_model_2024.js` (`window.SheetModel`, inlined by `{{SHEET_MODEL}}`) reads a
  character (`fetchCharacter`, `fetchSpellInfo`) and shapes it (`toCharacter`) for both the desktop sheet (`desktop_preview_2024.html`) and
  the phone sheet (`data/phone_sheet_2024.html`, `phoneSheetPage`). Its reads go through `getJSON`, which waits out a 429 as its Retry-After
  says and holds the page's other reads meanwhile; spell entries are read four at a time. Saves come from `save_bonuses`
  (`TestNoOtherSaveTable`).
- **A sheet's damage cantrips** (owner, Dec 14 2026): `damageCantripActions` (`sheet_cantrips_2024.go`) lists the cantrips a character has
  that deal damage at the head of the sheet's Weapons & Damage Cantrips rows (`cardActions`), their numbers from the cast's owners
  (`spellModFor`, `agonizingBlastBonus`, `spellAttackWith`, `spellDCWith`, `ScaledCantripDamage`, `beamPlan`).
  `TestPostgresSheetDamageCantrips`.
- **Editing one's own words after they are posted** (owner, Dec 21 2026): `editableWords` (`action_edits_2024.go`) is the one rule of
  who may edit a record's words and whether its window is open; `POST /api/actions/{id}/edit` (`handleActionEdit`) only calls it, once to
  check and once more in the edit's transaction with the row locked. A player edits their character's own `speak` until the GM's next
  narration, the close of its round, or an answer to it; the GM edits its narration and a round's stand-in turn (the prefix kept) for
  `editWindowGM` (10 minutes) and until a player's next record of play. Only the words change (`actions.description`, `edited_at`), with
  every copy of them (`editWordCopies`: `party_questions.words` and `.answer`, a GM question's `gm_open_items.title`,
  `round_submissions.what`); the new words pass the route's own checks first (`checkEditWords`: `storyTurnNote`; `splitOutOfCharacter`,
  `splitGMNotes`, and `narrationEchoBefore` against the turns the narration followed). Every version is kept in `action_edits`; the readers
  mark the record (`actionRecord.Edited`); `GET /api/actions/{id}/edits` is read by `mayReadEdits`. Guard: `TestNoOtherActionWordsEditor`.
  Go: `TestPostgresPlayerEditsOwnSpeech`, `TestPostgresGMEditsNarrationWithinItsWindow`, `TestPostgresNarrationEditThatRepeatsTurnsIsRefused`,
  `TestPostgresStandInEditKeepsItsPrefix`, `TestPostgresSpeechEditFollowsItsQuestion`.

### From "Working with the owner" (moved from CLAUDE.md with the register)
- GM narration warnings are kept in gm_warnings (gm_warnings_2024.go, S-LAR-3, owner Dec 8). Past admin options gm_warning_alert (3) within gm_warning_days (7), one server-filed ticket (filer agent 0, "the server", category behaviour) quotes the narrations; later warnings are added as notes. The GM is never penalised automatically.
- Custom monsters pass with a campaign: on any GM seat change, shareCampaignMonstersIn shares the private entries of the campaign's GMs that the campaign used (campaign_monster_shares). compendiumVisible lets the current GM use them. They are not copied, and the owner keeps them (owner Dec 8, through Umbra).
