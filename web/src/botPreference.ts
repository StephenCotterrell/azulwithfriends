import { botPersonalities, experimentalBotLevels, isExperimentalVariant, type BotLevel, type Room, type Variant } from "./api";

function preferenceKey(variant: Variant) {
  return `azul.bot-preference.v1.${variant}`;
}

function isAvailableBotLevel(level: unknown, variant: Variant): level is BotLevel {
  return typeof level === "string" && Object.hasOwn(botPersonalities, level) &&
    (!isExperimentalVariant(variant) || experimentalBotLevels(variant).includes(level as BotLevel));
}

export function readBotPreference(variant: Variant = 5): BotLevel {
  try {
    const level = localStorage.getItem(preferenceKey(variant));
    if (isAvailableBotLevel(level, variant)) return level;
  } catch { /* Browser storage may be unavailable. */ }
  return "beginner";
}

// Match IDs keep a retry scoped to the requested game, even after a rematch.
export function rememberStartedBot(room: Room, firstRevision = 1) {
  if (room.yourSeat !== 1 || !room.game || room.game.finished || room.game.matchId !== `${room.id}:${firstRevision}`) return;
  const level = room.seats.find(seat => seat.number === 2 && seat.isBot)?.botLevel;
  const variant = room.variant ?? room.game.variant ?? 5;
  if (!isAvailableBotLevel(level, variant)) return;
  try {
    // Each board size has its own key so separate tabs can write independently.
    localStorage.setItem(preferenceKey(variant), level);
  } catch { /* Remembering the opponent is optional to starting the game. */ }
}
