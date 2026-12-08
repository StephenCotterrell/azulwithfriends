package coachchat

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limit questions to game language before anything leaves the server. An
// unrecognized word rejects the whole question, rather than silently altering
// its meaning or sending names, handles, room links or pasted tokens upstream.
var questionWords = func() map[string]bool {
	const words = `
	a about across actually add added adding adjacent adjacency advantage affect after again against all also alternative alternatives am amount an and another any are around as ask at available avoid award awarded awards
	back bad bag base because before begin beginner behind best better between big black blue board bonus bonuses bot both bottom break build but by
	can cannot cap carry center centre change changes check choose choosing choice choices chosen classic close closed closes closing coach column columns color colors colour colours combination combined compare compared comparing competitive complete completed completes completing consequence consequences consider considering could cost costs count counted counting current currently
	danger dark decide deciding decision deduction deductions defender defensive deny destination determine determined diagonal did difference different difficult difficulty disadvantage discard discarded discards do does doing down draft drafted drafting drafts draw draws
	each earn earned earning easier easy effect effects either else empty end ended ending endgame ends enough estimate estimated estimates evaluate evaluated even exactly exchange explain explanation extra
	factory factories fall favorable favour favor few fewer fill filled filling final finish finished finishes first fit fits floor following for forecast from full future
	gain gained gains game gap gaps get gets getting give gives go going gone good group groups guess guessed
	had happen happened happens hard has have help helps here high higher horizon horizontal how hypothetical hypothetically
	i if impact impacts immediate immediately in include included includes including incomplete increase instead into is it its itself
	keep keeping know known last later least leave leaves left legal less let level likely line lines long longer look lose loses loss lost low lower
	make makes many margin marker match matched matches matching matter matters maximize maximum me mean means might minimum minus missing model modeled modelling more most move moves much my
	near need negative net new next no not now number of off offer offers on once one only open opening opponent opponents opportunities opportunity optimal option options or order other our out outcome over overflow
	part pattern patterns penalties penalty pick picked picking picks place placed placement placements placing plan planned planning play played player players playing plays please plus point points pool position possible possibly potential predict predicted prediction predictions prefer preferable preferred preserve priority probable project projected projection projections purple put
	rack random rank ranked ranking rather reach real really reason reasons recommend recommendation recommended red refill refills remaining remove reply replies responding response result results reward rewards right risk risky round rounds row rows
	safe safer same save score scored scores scoring second see select selected selection set sets shape should show shown shows side simulate simulated simulation single size skip slot slots so some source spill spilled spills spent spot spots start starts still strategy strong stronger suggest suggested suggestion suggestions sum supply sure
	take taken takes taking tell than that the their them then there these they third this those three tie tied ties tile tiles timing to together top total totals trade tradeoff tradeoffs trigger triggered triggers turn turns two
	unawarded uncertain uncertainty under undo unknown until up use used using usually value values versus vertical visible vs wait waiting wall walls want was wasted we weight weighs were what when where whether which white who whole why will win winning wins with within without worth would wrong
	yellow yes yet you your zero first second third fourth fifth four five six seven eight nine ten`
	m := make(map[string]bool)
	for w := range strings.FieldsSeq(words) {
		m[w] = true
	}
	return m
}()

var gamePhrases = strings.NewReplacer("what's", "what is", "why's", "why is", "can't", "cannot",
	"don't", "do not", "doesn't", "does not", "isn't", "is not", "i'm", "i am", "it's", "it is",
	"bot's", "bot", "coach's", "coach", "opponent's", "opponent", "first-player", "first player",
	"round-end", "round end", "end-game", "endgame")

func NormalizeQuestion(raw string) (string, bool) {
	if len(raw) > 1280 || !utf8.ValidString(raw) || utf8.RuneCountInString(raw) > 320 {
		return "", false
	}
	text := strings.ToLower(strings.TrimSpace(raw))
	text = gamePhrases.Replace(strings.ReplaceAll(text, "’", "'"))
	words := strings.Fields(strings.Trim(text, "?!., "))
	if len(words) == 0 {
		return "", false
	}
	for i, word := range words {
		// Punctuation between words is fine. Internal separators (for example
		// in a hostname or pasted identifier) are never removed.
		word = strings.TrimRight(word, ",?!")
		if !questionWords[word] {
			n, err := strconv.Atoi(word)
			if err != nil || n < 0 || n > 199 || strconv.Itoa(n) != word {
				return "", false
			}
		}
		words[i] = word
	}
	return strings.Join(words, " "), true
}
