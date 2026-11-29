package verify

import (
	"testing"
	"time"
)

func TestParseRDAPResponse(t *testing.T) {
	payload := []byte(`{
		"ldhName": "EXAMPLE-PHISH.COM",
		"events": [
			{"eventAction": "registration", "eventDate": "2026-11-20T00:00:00Z"},
			{"eventAction": "expiration", "eventDate": "2027-11-20T00:00:00Z"}
		],
		"entities": [
			{
				"roles": ["registrar"],
				"vcardArray": ["vcard", [["version",{},"text","4.0"],["fn",{},"text","Example Registrar LLC"]]],
				"entities": [
					{
						"roles": ["abuse"],
						"vcardArray": ["vcard", [["email",{},"text","abuse@registrar.example"]]]
					}
				]
			}
		]
	}`)
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	info := ParseRDAPResponse(payload, now)
	if info.AgeDays != 9 {
		t.Fatalf("AgeDays = %d, want 9", info.AgeDays)
	}
	if info.Registrar != "Example Registrar LLC" {
		t.Fatalf("Registrar = %q", info.Registrar)
	}
	if info.AbuseEmail != "abuse@registrar.example" {
		t.Fatalf("AbuseEmail = %q", info.AbuseEmail)
	}
}

func TestInspectHTMLSignals(t *testing.T) {
	phishHTML := []byte(`<html><head><title>Login</title><link rel="icon" href="https://f3nri.com/favicon.ico"></head><body><form><input type="password" name="pw"></form></body></html>`)
	login, hotlink, parked := inspectHTMLSignals(phishHTML, "Login", "", []string{"f3nri.com"})
	if !login || !hotlink || parked {
		t.Fatalf("got login=%v hotlink=%v parked=%v, want true/true/false", login, hotlink, parked)
	}

	parkHTML := []byte(`<html><head><title>Domain For Sale</title></head><body>This domain is for sale courtesy of GoDaddy</body></html>`)
	login2, hotlink2, parked2 := inspectHTMLSignals(parkHTML, "Domain For Sale", "This domain is for sale", []string{"f3nri.com"})
	if login2 || hotlink2 || !parked2 {
		t.Fatalf("got login=%v hotlink=%v parked=%v, want false/false/true", login2, hotlink2, parked2)
	}
}
