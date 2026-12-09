package main

import (
	"errors"
	"strconv"

	"github.com/StephenCotterrell/azulwithfriends/internal/coachchat"
	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/httpapp"
)

// Read the dedicated key only after explicitly enabling questions and supplying
// both attempt limits. No general-purpose OpenAI key is inherited.
func configuredPracticeQuestions(practiceReady bool, getenv func(string) string) (*httpapp.PracticeQuestions, error) {
	if getenv("AZUL_PRACTICE_QUESTIONS_ENABLED") != "true" {
		return nil, nil
	}
	if !practiceReady {
		return nil, errors.New("practice questions require enabled account practice")
	}
	global, globalErr := strconv.Atoi(getenv("AZUL_PRACTICE_QUESTIONS_GLOBAL_LIMIT"))
	perAccount, accountErr := strconv.Atoi(getenv("AZUL_PRACTICE_QUESTIONS_PER_ACCOUNT_LIMIT"))
	limits := database.PracticeQuestionLimits{Global: global, PerAccount: perAccount}
	if globalErr != nil || accountErr != nil || !limits.Valid() {
		return nil, errors.New("practice questions require explicit positive attempt limits within the pilot ceilings")
	}
	provider, err := coachchat.NewOpenAI(getenv("AZUL_PRACTICE_QUESTIONS_OPENAI_KEY"))
	if err != nil {
		return nil, errors.New("practice questions require a dedicated OpenAI key")
	}
	return httpapp.NewPracticeQuestions(getenv("AZUL_PRACTICE_QUESTIONS_USER_IDS"), provider, limits)
}
