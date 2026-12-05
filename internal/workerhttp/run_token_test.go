package workerhttp

import "testing"

func TestARunTokenMustBeTheCoordinatorsHex(t *testing.T) {
	for token, valid := range map[string]bool{
		"": true,
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef": true,
		"not hex": false,
		"0123456789ABCDEF0123456789abcdef0123456789abcdef0123456789abcdef": false,
	} {
		if got := runTokenPattern.MatchString(token); got != valid {
			t.Errorf("%q: valid = %v, want %v", token, got, valid)
		}
	}
}

func TestATurnTokenMustBeTheCoordinatorsShape(t *testing.T) {
	mac := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for token, valid := range map[string]bool{
		"":                                true,
		"turn.chat_prj_x_1:turn:3." + mac: true,
		"turn.." + mac:                    false,
		"turn.a b." + mac:                 false,
		mac:                               false,
		"turn.att_1." + mac[:63]:          false,
	} {
		if got := turnTokenPattern.MatchString(token); got != valid {
			t.Errorf("%q: valid = %v, want %v", token, got, valid)
		}
	}
}
