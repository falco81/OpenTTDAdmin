package main

import "testing"

func TestDecentName(t *testing.T) {
	tags := []string{"[Admin]", "«Šéf»", "[A]"}
	for name, want := range map[string]string{
		"Admin": "", "(Admin) Pepa": "Pepa", "Pepa [ADM1N]": "Pepa", "@dmin": "", "Аdmin Bob": "Bob", "Server Admin": "", "M0derátor-Eva": "Eva",
		"admin123": "", "Šéf Karel": "Karel", "sef": "", "Správce": "", "mod 5": "", "[Mod]Jan": "Jan", "administrator_Joe": "Joe", "Admin!": "", "!Admin": "", "VIP|Tom": "Tom", "A.d.m.i.n": "", "a d m 1 n": "", "SuperAdmin Jan": "Jan", "Admln": "", `"Admin" Jan`: "Jan", "„admin“": "", "{{Admin}}": "", "~*ADMIN*~ Eva": "Eva", "|Admin| Iva": "Iva", "-=[Mod]=- Ota": "Ota", "'vip'": "", "<Admin>Bob": "Bob", "°admin°": "", "0wner": "", "s3rver": "",
	} {
		if got, bad := decentName(name, commonTeamWords, tags); !bad || got != want {
			t.Errorf("%q: %q %v", name, got, bad)
		}
	}
	for _, name := range []string{"Falco", "Badminton", "Modrý vlak", "Jan a Petr", "Player 12", "Modest", "Vipera", "[CZ] Honza", "Rooter", "2cc", "J. K. R.", "Hostinec", "Mody", "Systematik", "Иван", "???"} {
		if got, bad := decentName(name, commonTeamWords, tags); bad || got != name {
			t.Errorf("%q: %q", name, got)
		}
	}
	if foldName("Fálc0") != foldName("falco") {
		t.Error("names that look the same")
	}
}

func TestTeamWords(t *testing.T) {
	g, err := parseRules(`{"rules":{"team_names":{"on":true}}}`)
	if err != nil || g.Rules[teamNames].Words != commonTeamWords || g.Rules["bad_words"].Words != commonRudeWords {
		t.Error(err, g.Rules[teamNames])
	}
	if g.Lang = "en"; g.check() != nil || g.Rules[teamNames].Words != commonTeamWords {
		t.Error("check")
	}
}

func TestWrappedWords(t *testing.T) { // the words of the administrator may have brackets as well
	for name, want := range map[string]string{"Boss": "", "(boss) Jan": "Jan", "Bossy": "Bossy", "Kingdom": "", "(": "("} {
		if got, _ := decentName(name, `[Boss], "king*", (), *`, nil); got != want {
			t.Errorf("%q: %q", name, got)
		}
	}
	if len(commonTeamWords) > 2000 {
		t.Error("too long to be saved")
	}
}
