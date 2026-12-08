import type { ReactNode } from "react";
import type { HistoricalTable } from "./api";

export function resultOutcome(tied: boolean, winner: number, yourSeat: number, name: (seat: number) => string) {
  return tied ? "You tied" : winner === yourSeat ? "You won" : `${name(winner)} won`;
}

export function FinalScoreCard({ table, name, yourSeat, beforeBreakdown, children }: {
  table: HistoricalTable; name: (seat: number) => string; yourSeat: number; beforeBreakdown?: ReactNode; children?: ReactNode;
}) {
  const tied = table.winners.length === 2;
  const winner = table.winners[0];
  const [first, second] = table.players;
  const [winnerScore, otherScore] = winner === 2 ? [second.score, first.score] : [first.score, second.score];
  const equalPoints = winnerScore === otherScore;
  const outcome = resultOutcome(tied, winner, yourSeat, name);
  return <section className="results" aria-label="Game result">
    <h2>{outcome}{table.timedOutSeat ? " on time" : <> <span className="result-totals">{winnerScore}–{otherScore}</span></>}</h2>
    {table.timedOutSeat ? <p>{table.timedOutSeat === yourSeat ? "You" : name(table.timedOutSeat)} ran out of time. Score at timeout was {winnerScore}–{otherScore}.</p> :
      equalPoints && <p>{tied ? "Both players tied on points and completed rows." : "Completed horizontal rows decided the tie."}</p>}
    {beforeBreakdown}
    <table><caption className="sr-only">Scoring breakdown</caption><thead><tr><th scope="col">Points</th>
      {[1,2].map(seat => <th key={seat} scope="col"><span title={name(seat)}>{name(seat)}</span></th>)}</tr></thead>
      <tbody>{table.timedOutSeat ? <tr><th scope="row">At timeout</th>{table.players.map((p, i) => <td key={i}>{p.score}</td>)}</tr> :
      (["Wall & floor", "Row bonuses", "Column bonuses", "Color bonuses", "Total"] as const).map((label, index) =>
        <tr key={label}><th scope="row">{label}</th>{table.players.map((p, seat) => {
          const { rows, columns, colors } = p.bonus;
          return <td key={seat}>{[p.score - rows - columns - colors, rows, columns, colors, p.score][index]}</td>;
        })}</tr>
      )}</tbody>
    </table>
    {children}
  </section>;
}
