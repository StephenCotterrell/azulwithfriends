import type { ReactNode } from "react";
import type { Board, Color, DraftBranch, HistoricalTable, Move, RoundScore } from "./api";
import { Ceramic } from "./Ceramic";
import { TableIcon } from "./TableActions";

export const placementPrompt = "Choose a pattern line or the floor";
export const floorCosts = [1, 1, 2, 2, 2, 3, 3];
export const sourceName = (source: number) => source === 0 ? "Center" : `Factory ${source}`;

export type TileGroup = { source: number; color: Color; count: number };
export type TileSupply = Pick<HistoricalTable, "factories" | "center" | "markerInCenter">;

export function SupplyTiles({ table, palette, selected, canPick, onPick, guideId, showFactoryKeys }: {
  table: TileSupply; palette: readonly Color[]; selected: TileGroup | null; guideId?: string; showFactoryKeys?: boolean;
  canPick: (source: number, color: Color) => boolean;
  onPick: (group: TileGroup, button: HTMLButtonElement, keyboard: boolean) => void;
}) {
  function draftButton(source: number, color: Color, tiles: Color[], index: number) {
    const count = tiles.filter(tile => tile === color).length;
    // Each factory tile is clickable. Matching tiles share one keyboard stop.
    const enabled = canPick(source, color);
    const duplicate = source !== 0 && tiles.indexOf(color) !== index;
    return <button key={source === 0 ? color : index} type="button" className="tile-group" data-source={source} data-color={color}
      data-draft-slot={source === 0 ? undefined : index}
      aria-label={`Take ${count} ${color} from ${sourceName(source)}`} tabIndex={duplicate ? -1 : undefined}
      aria-pressed={selected?.source === source && selected.color === color}
      aria-describedby={enabled ? guideId : undefined} data-tutorial-target={guideId && enabled && !duplicate ? true : undefined}
      disabled={!enabled} onClick={event => onPick({ source, color, count }, event.currentTarget, event.detail === 0)}>
      <Ceramic color={color} />
      {source === 0 && count > 1 && <span className="tile-quantity" aria-hidden="true">×{count}</span>}
    </button>;
  }
  return <>
    <div className="factory-rack">{table.factories.map((tiles, index) =>
      <div className="plate" key={index} role="group" data-factory-key={showFactoryKeys ? index + 1 : undefined}
        aria-label={`${sourceName(index + 1)}${tiles.length ? "" : ", empty"}`}>
        {tiles.map((color, slot) => draftButton(index + 1, color, tiles, slot))}
      </div>
    )}</div>
    <div className="table-center">
      <h3>Center</h3>
      <div className="center-groups">
        <span className={`first-marker${table.markerInCenter ? "" : " draft-sizer"}`} aria-hidden={!table.markerInCenter || undefined}
          role="img" aria-label="First-player marker" title="The first center draft takes this marker"><Ceramic color="first" /></span>
        {palette.map(color => table.center.includes(color) ? draftButton(0, color, table.center, 0) :
          <span key={color} className="tile-group draft-sizer" aria-hidden="true"><Ceramic color={color} /></span>)}
        {!table.center.length && !table.markerInCenter && <span className="empty-plate">Empty</span>}
      </div>
    </div>
  </>;
}

type PatternLine = Board["lines"][number];

function PatternTiles({ row, line, added = 0, projected = 0, pick }: {
  row: number; line: PatternLine; added?: number; projected?: number; pick?: Color;
}) {
  const firstFilled = row - line.count;
  return Array.from({ length: row }, (_, col) => {
    const filled = col >= firstFilled;
    const preview = !filled && col >= firstFilled - projected;
    return <Ceramic key={col} color={filled ? line.color || undefined : preview ? pick : undefined}
      preview={preview} arrival={filled && col < firstFilled + added} />;
  });
}

export function ReadOnlyPatternRow({ row, line, added, compact = false }: {
  row: number; line: PatternLine; added?: number; compact?: boolean;
}) {
  const description = `Pattern line ${row}, ${line.count} of ${row}${line.color ? " " + line.color : ""}`;
  return <div className="pattern-row" data-draft-pattern={compact ? row : undefined} data-preview-line={added !== undefined ? row : undefined}
    role="img" aria-label={added ? `${description}, ${added} newly placed` : description}>
    <span className="row-note">{row}</span><PatternTiles row={row} line={line} added={added} />
  </div>;
}

export function BoardWallRow({ row, wall, line, palette, scored, preview }: {
  row: number; wall: boolean[]; line: PatternLine; palette: readonly Color[]; scored?: boolean; preview?: boolean;
}) {
  return <div className="wall-row" role="group" aria-label={`Wall row ${row}`} data-preview-wall-row={preview ? row : undefined}>
    {wall.map((filled, col) => {
      const color = palette[(col - (row - 1) + palette.length) % palette.length];
      const pending = !filled && line.count === row && line.color === color;
      return <span key={col} data-scored={filled && scored || undefined} role="img"
        aria-label={`${color}, ${filled ? "filled" : pending ? "pending until end of round" : "empty"}`}
        title={pending ? "Completed pattern line: this tile will move here at the end of the round." : undefined}>
        <Ceramic color={color} ghost={!filled} pending={pending} />
      </span>;
    })}
  </div>;
}

export function FloorPenalties({ floor, previewMarker = false, added }: {
  floor: Board["floor"]; previewMarker?: boolean; added?: number;
}) {
  return <ol className="floor" aria-label="Floor penalties" data-preview-floor={added !== undefined || undefined}>
    {floorCosts.map((cost, index) => {
      const preview = previewMarker && index === floor.length;
      const tile = preview ? "first" : floor[index];
      const label = tile === "first" ? "first-player marker" : tile ?? "empty";
      const arrival = added !== undefined && index >= floor.length - added && index < floor.length;
      return <li key={index} data-draft-floor={added === undefined ? index : undefined}>
        <span className="sr-only">Floor space {index + 1}, {preview && "preview of "}{label}{arrival && ", newly placed"}, minus {cost}</span>
        <Ceramic color={tile} preview={preview} arrival={arrival} /><span className="floor-cost" aria-hidden="true">{`−${cost}`}</span>
      </li>;
    })}
  </ol>;
}

export function PlayerBoard({ player, palette, anticipatedScore, seat, own, name, selected, previewMarker, busy, legalMoves, onPlace, instruction, saving, previous, round, compact = false, alignedFloor = false, floorOnlyFocus, guideId, scoredRows, modeSwitch, compactSelection, tentative, children }: {
  player: Board; palette: readonly Color[]; anticipatedScore?: number; seat: number; own: boolean; name: string; selected: TileGroup | null; legalMoves: Move[];
  previewMarker: boolean; busy: boolean;
  onPlace: (row: number, clickCount: number) => void; instruction?: string; saving: boolean; previous?: RoundScore; round?: number; compact?: boolean; alignedFloor?: boolean;
  floorOnlyFocus?: boolean; guideId?: string; scoredRows?: number[];
  modeSwitch?: ReactNode; compactSelection?: ReactNode; tentative?: DraftBranch; children?: ReactNode;
}) {
  const allowed = (row: number) => own && !!selected && legalMoves.some(move =>
    move.source === selected.source && move.color === selected.color && move.row === row);
  const showAnticipatedScore = anticipatedScore !== undefined && anticipatedScore !== player.score;
  const savingSelection = !!selected && saving;
  const floorHeading = <h3 className="board-heading" data-floor-only={floorOnlyFocus || undefined}
    tabIndex={floorOnlyFocus ? -1 : undefined} aria-describedby={floorOnlyFocus ? "draft-selection" : undefined}>Floor</h3>;
  const floor = <FloorPenalties floor={player.floor} previewMarker={previewMarker}
    added={tentative && tentative.toFloor + Number(tentative.markerToFloor)} />;
  return <section className={`player-board${own ? " own" : ""}${compact ? " compact" : ""}`} data-draft-seat={seat} data-staged-board={tentative ? true : undefined}
    aria-label={`${name}, seat ${seat}${compact ? ", opponent board" : ""}`}>
    <header className="board-header">
      <div className="board-player">{compact && <span className="opponent-label">Opponent</span>}
        <h2 title={name}>{name} {own && !guideId && <small>You</small>}</h2>
        {tentative && <span className="stage-board-label">Tentative · before scoring</span>}
      </div>
      {modeSwitch}
      <p className="points"><strong>{player.score}</strong><span className="sr-only"> points</span>{showAnticipatedScore && <>{" "}
        <strong className="score-preview" title="Includes bonuses for completed wall rows, columns and colors" aria-hidden="true">({anticipatedScore})</strong>
        <span className="sr-only">, {anticipatedScore} points with bonuses for completed wall rows, columns and colors</span>
      </>}<span aria-hidden="true"> pts</span>
        {showAnticipatedScore && <span className="score-bonus-key" aria-hidden="true">With wall bonuses</span>}
      </p>
    </header>
    {alignedFloor && <div className="board-caption">
      <span className="board-prompt draft-sizer" aria-hidden="true"><TableIcon name="place" />{placementPrompt}</span>
      <p className={`board-message ${savingSelection ? "board-progress" : "draft-sizer"}`} aria-hidden={!savingSelection}>
        <span className="saving-mark" aria-hidden="true" />Saving your move…
      </p>
      {!savingSelection && compactSelection}
      {!savingSelection && (selected && instruction
        ? <div className="board-prompt board-hint"><TableIcon name="place" />{instruction}</div>
        : <div className="board-columns"><span>Pattern lines</span><span>Wall</span></div>)}
    </div>}
    <div className={`board-grid${alignedFloor ? " aligned-floor-grid" : ""}`}>
      {player.lines.map((line, index) => {
        const row = index + 1;
        const enabled = allowed(row);
        const capacity = row - line.count;
        const overflow = enabled ? Math.max(0, selected!.count - capacity) : 0;
        const floorLabel = overflow ? `${overflow} ${overflow === 1 ? "tile" : "tiles"} to floor` : "";
        const projected = enabled ? Math.min(capacity, selected!.count) : 0;
        const blocked = !selected || enabled || guideId ? "" : line.count >= row ? "line full" :
          line.count && line.color !== selected.color ? `line already holds ${line.color}` : `${selected.color} already on this wall row`;
        const added = tentative?.move.row === row ? tentative.placed : 0;
        const description = `Pattern line ${row}, ${line.count} of ${row}${line.color ? " " + line.color : ""}${added ? `, ${added} newly placed` : ""}`;
        return <div key={row} className="board-row">
          {own ? <button type="button" className="pattern-row" data-row={row} data-draft-pattern={row} data-legal={enabled ? "yes" : undefined}
            data-tutorial-target={guideId && enabled ? true : undefined} disabled={!enabled || busy}
            aria-label={enabled ? `Place on pattern line ${row}, ${line.count} of ${row} filled${floorLabel ? `, ${floorLabel}` : ""}` : description + (blocked ? `, unavailable, ${blocked}` : "")}
            aria-describedby={enabled ? guideId ?? "draft-selection" : undefined} onClick={event => onPlace(row, event.detail)}>
            <span className="line-label" aria-hidden="true">
              <span className="line-number">{row}</span>
              {overflow > 0 && <span className="overflow-note" title={floorLabel}>{overflow} to floor</span>}
            </span>
            <span className="pattern-tiles"><PatternTiles row={row} line={line} projected={projected} pick={selected?.color} added={added} /></span>
          </button> : <ReadOnlyPatternRow row={row} line={line} compact={compact} />}
          <BoardWallRow row={row} wall={player.wall[index]} line={line} palette={palette} scored={scoredRows?.includes(row)} />
        </div>;
      })}
      {alignedFloor && <>
        <div className="aligned-floor-strip">{floorHeading}{floor}</div>
        {!guideId && <button type="button" className={`floor-action aligned-floor-action${selected ? "" : " draft-sizer"}`}
          data-row={0} disabled={!allowed(0) || busy} aria-hidden={!selected || undefined}
          aria-describedby={selected ? "draft-selection" : undefined} onClick={event => onPlace(0, event.detail)}>Place on floor</button>}
      </>}
    </div>
    {!alignedFloor && <><div className="floor-caption">{floorHeading}</div>{floor}</>}
    {children}
    {previous && !compact && <p className="round-score">Round {round} <span>+{previous.wall} wall</span><span>−{previous.penalty} floor</span></p>}
  </section>;
}
