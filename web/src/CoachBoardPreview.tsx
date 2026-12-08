import { useId } from "react";
import type { Color, DraftBranch, DraftPreview } from "./api";
import { BoardWallRow, FloorPenalties, ReadOnlyPatternRow } from "./TableBoard";
import "./coach-board-preview.css";

export function CoachBoardPreview({ preview, branch, palette }: {
  preview: DraftPreview; branch: DraftBranch; palette: readonly Color[];
}) {
  const titleId = useId();
  const floorArrivals = branch.toFloor + Number(branch.markerToFloor);
  const tiles = (count: number) => `${count} ${branch.move.color} ${count === 1 ? "tile" : "tiles"}`;
  return <section className="coach-board-preview" data-coach-board-preview aria-labelledby={titleId}>
    <h4 id={titleId}>Your board preview</h4>
    <p className="preview-timing">After the draft, before scoring.</p>
    <div className="board-grid preview-grid">
      <span className="preview-column">Pattern lines</span><span className="preview-column">Wall</span>
      {preview.lines.map((line, index) => {
        const row = index + 1;
        return <div key={row} className="board-row">
          <ReadOnlyPatternRow row={row} line={line} added={branch.move.row === row ? branch.placed : 0} />
          <BoardWallRow row={row} line={line} wall={preview.wall[index]} palette={palette} preview />
        </div>;
      })}
    </div>
    <div className="preview-floor-strip"><span className="preview-column">Floor</span>
      <FloorPenalties floor={preview.floor} added={floorArrivals} />
    </div>
    {branch.placed + floorArrivals > 0 && <p className="preview-arrivals">Outlined tiles are new.</p>}
    <p className="preview-outcome">
      {branch.placed > 0 && <span>{tiles(branch.placed)} to line {branch.move.row}{branch.completedLine ? ", now full." : "."} </span>}
      {branch.toFloor > 0 && <span>{tiles(branch.toFloor)} to the floor. </span>}
      {branch.tookMarker && <span data-preview-marker>{branch.markerToFloor ? "First-player marker to the floor." : "First-player marker taken with a full floor."}
        {!branch.gameEnded && " You go first if another round starts."} </span>}
      {branch.discarded > 0 && <span data-preview-discard>{tiles(branch.discarded)} discarded.</span>}
    </p>
  </section>;
}
