package main

import (
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/httpapp"
)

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

func TestDisabledCoachQuestionsSkipProviderConfiguration(t *testing.T) {
	if err := configureCoachQuestions(nil, func(string) string {
		t.Fatal("disabled private Labs read question configuration")
		return ""
	}); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"", "false", "TRUE"} {
		err := configureCoachQuestions(&httpapp.Labs{}, func(key string) string {
			if key != "AZUL_COACH_QUESTIONS_ENABLED" {
				t.Fatalf("disabled questions read %s", key)
			}
			return flag
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
