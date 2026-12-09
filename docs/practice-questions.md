# Paid questions in Coach practice

In **My Games**, start or resume Classic practice against Beginner. Stage a move and open **Why this move?**. An invited account can then choose **Ask about this move**, type a question about the staged choice and submit it. Opening the form and reading the engine lesson are free. **Keep move**, **Try again** and **Undo** remain available while a question is pending or unavailable. The question control only appears on a staged move with a free lesson.

The server recognizes supported questions about placement, scoring, the floor, wall, first-player marker or legal alternative. For example, try “What happens to my floor?” It sends a standard question for that topic and up to nine relevant public engine statements. The model chooses up to three fact IDs. The app displays only the matching engine wording and checks the account, seat, match, revision, move and receipt again before returning the answer. If the facts cannot answer the question, the app says so. The request contains no player or room identifiers, raw question, board history or hidden tiles.

## Pilot limits

The operator grants a lifetime number of **attempts** for the whole pilot and per verified account. One attempt can be used per account and board revision, even if the player stages a different destination. The server reserves a slot in PostgreSQL before dispatch. Failed, cancelled and uncertain requests consume their reservations. Reopening the form, restarting, deploying another replica or signing out cannot refill them.

The absolute ceilings are **12 total and 6 per account**. All replicas must use the same writable database, schema and settings. The first reservation records its configured limits. A lower limit used in a later reservation also becomes a ceiling for the whole pilot. Raising environment values afterward cannot undo that decision. New funding beyond the recorded ceiling requires a separate review.

Only one paid request can be outstanding across the pilot. A definitive reply releases that gate and leaves its spent slot in place. A crash or an unknown provider outcome can leave one reservation open. Ordinary game actions do not wait for model completion. Stage receipts retain the free game's existing process-local behavior: after a server restart or routing change, a stale receipt requires another preview; a new preview cannot repeat a paid attempt at that revision.

## Operator checklist

1. Review migration **020** before approving a release. Railway's existing pre-deploy command, `/app/server migrate`, applies it on deployment. Use the operator connection to migrate and the existing restricted application role to serve. Keep `AZUL_PRACTICE_QUESTIONS_ENABLED` unset or `false` during the rollout. Leave the existing account practice and Private Labs settings alone.
2. Verify migration 020 succeeded and the two new ledger tables are in the same writable database used by all app replicas. The application role needs only SELECT and INSERT on `practice_question_attempts` and `practice_question_completions`. The runtime role should not own the tables or have UPDATE, DELETE or TRUNCATE privileges. With paid questions still off, check My Games → Start practice game → Why this move? → Try again / Keep move.
3. Verify Stephen's and Emily's exact immutable Clerk user IDs against the production issuer already used by My Games. Configure them server-side as the comma-separated `AZUL_PRACTICE_QUESTIONS_USER_IDS`. Confirm the existing dedicated project key belongs to the intended OpenAI organization and project and can use the pinned model. Bind the sealed key to `AZUL_PRACTICE_QUESTIONS_OPENAI_KEY`. The app uses the Responses API with `gpt-5.4-mini-2026-03-17`, a request body capped at 8192 bytes, at most 128 output tokens and no automatic retries.
4. Choose the lifetime allowance before the first approved request. For a four-question trial with two questions each, set `AZUL_PRACTICE_QUESTIONS_GLOBAL_LIMIT=4` and `AZUL_PRACTICE_QUESTIONS_PER_ACCOUNT_LIMIT=2`. Check promotional and purchased credit balances and Auto Recharge for the intended organization. In the dedicated project, open **Settings → Limits → Spend → Edit spend limit**, choose a monthly dollar amount, switch on **Enforce a hard limit**, then save. Spend alerts allow traffic to continue, and hard-limit enforcement can lag. [OpenAI spend controls](https://developers.openai.com/api/docs/guides/spend-limits) · [API credits and billing](https://developers.openai.com/api/docs/guides/chatgpt-api-credits)
5. After operator approval, set `AZUL_PRACTICE_QUESTIONS_ENABLED=true` and restart the service. Open a staged lesson as an ordinary signed-in account and confirm only the free controls appear. With an invited account, open the form and verify the ledger is unchanged. Submit one question only when ready to consume one of the chosen lifetime slots. Check the answer, the ledger counts and the free Keep/Undo flow. The second account can verify that the form opens without spending.
6. To stop paid dispatches, set the paid flag to `false` on every replica and let in-flight calls drain. Keep both ledger tables. If there is an open attempt or after a database restore or failover that could have lost committed writes, leave questions disabled while reconciling the ledger against provider usage. Never delete reservation rows or replay a possibly dispatched request. When prior spend cannot be established, keep paid questions off. The ordinary engine coach remains available.

Use these read-only counts for the smoke and rollback checks. An attempt without a completion can still be in flight.

```sql
SELECT count(*) AS spent, count(*) - count(c.attempt_key) AS open
FROM practice_question_attempts a
LEFT JOIN practice_question_completions c USING (attempt_key);
```
