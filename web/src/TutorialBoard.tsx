import type { ReactNode } from "react";
import { colorsForVariant, type Board } from "./api";
import { PlayerBoard, SupplyTiles, type TileGroup, type TileSupply } from "./TableBoard";
import "./table.css";
import "./match-controls.css";
import "./tutorial-board.css";

const palette = colorsForVariant(5);
const guideId = "tutorial-instruction";

type TutorialBoardProps = {
  table: TileSupply & { player: Board };
  draft: TileGroup;
  phase: "pick" | "place" | "observe";
  rows?: number[];
  onPick: () => void;
  onPlace: (row: number) => void;
  instruction: ReactNode;
  result?: ReactNode;
  scoredRows?: number[];
};

export function TutorialBoard({ table, draft, phase, rows = [], onPick, onPlace, instruction, result, scoredRows }: TutorialBoardProps) {
  const selected = phase === "place" ? draft : null;
  return <div className="tutorial-board game-table playing">
    <div className="tutorial-round-stage">
      <div className="tutorial-draft-stage" inert={Boolean(result)}>
        <section className="supply" aria-label="Drafting area">
          <h2 className="factory-title">Factories</h2>
          <SupplyTiles table={table} palette={palette} selected={selected} guideId={guideId}
            canPick={(source, color) => phase === "pick" && source === draft.source && color === draft.color}
            onPick={onPick} />
        </section>
        {instruction}
      </div>
      {result}
    </div>
    <PlayerBoard player={table.player} palette={palette} seat={1} own name="Your board"
      selected={selected} legalMoves={rows.map(row => ({ source: draft.source, color: draft.color, row }))}
      onPlace={(row, clicks) => { if (clicks < 2) onPlace(row); }}
      previewMarker={selected?.source === 0 && table.markerInCenter}
      busy={false} saving={false} alignedFloor guideId={guideId} scoredRows={scoredRows} />
  </div>;
}
