package game

import "fmt"

// RerollOneD20 is Heroic Inspiration's reroll of a D20 Test (PHB 2024 p.11 and the sidebar: "reroll one of those dice, not both"
// when the roll had Advantage or Disadvantage; SRD-GL-HeroicInspiration-1). One die is rolled again (fresh) and the d20 that counts
// is chosen again. With two dice the lower one is rerolled, the only one whose reroll can help: with Advantage it is the die that
// didn't count (the higher stays and the new one may beat it), with Disadvantage it is the die that counted (the higher one stays
// as the other die). mode is "advantage" or "disadvantage" for two dice, anything else for one.
func RerollOneD20(mode string, dice [2]int, fresh int) (natural int, after [2]int) {
	if mode != "advantage" && mode != "disadvantage" || dice[1] == 0 {
		return fresh, [2]int{fresh, 0}
	}
	kept := max(dice[0], dice[1])
	after = [2]int{kept, fresh}
	if mode == "advantage" {
		return max(kept, fresh), after
	}
	return min(kept, fresh), after
}

// RerollOne rerolls one d20 of the attack roll (RerollOneD20) and judges it again.
func (a AttackRoll) RerollOne(o AttackOutcome, fresh int) AttackOutcome {
	n, dice := RerollOneD20(o.Mode, o.Dice, fresh)
	return a.judge(AttackOutcome{Natural: n, Dice: dice})
}

// RerollOne rolls one d20 of the saving throw again (RerollOneD20) and judges it; why says what rerolled it.
func (r SaveResult) RerollOne(why string) SaveResult {
	if !r.Rolled() {
		return r
	}
	fresh := RollDie(20)
	before := r.Total
	n, dice := RerollOneD20(r.Save.Mode(), r.Dice, fresh)
	out := SaveResult{Save: r.Save, Natural: n, Dice: dice, Changed: append([]string{}, r.Changed...)}.judge()
	out.Changed = append(out.Changed, fmt.Sprintf("%s: %d before", why, before))
	return out
}
