package main

import "testing"

func TestPrivateCoachActivationIsIndependentOfDevelopment(t *testing.T) {
	t.Setenv("AZUL_MY_GAMES_ACCOUNTS_ENABLED", "true")
	t.Setenv("AZUL_LABS_ENABLED", "true")
	t.Setenv("AZUL_PRIVATE_COACH_ENABLED", "")
	if privateCoachEnabled("pk_live_fixture") || !privateCoachEnabled("pk_test_fixture") {
		t.Fatal("enabling the local Labs preview must keep the production pilot dark")
	}
	t.Setenv("AZUL_LABS_ENABLED", "")
	t.Setenv("AZUL_PRIVATE_COACH_ENABLED", "true")
	if !privateCoachEnabled("pk_live_fixture") || privateCoachEnabled("pk_test_fixture") {
		t.Fatal("production and development must use their respective switches")
	}
}
