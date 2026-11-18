/**
 * Telegram-specific guards for the `telegram-bot` piece.
 *
 * The piece builds `https://api.telegram.org/bot<token>/<method>`, so a wrong
 * token gives Telegram's bare `404 Not Found` with no hint about the cause.
 * We check the token shape before calling the API and return an error that
 * says what to fix.
 *
 * The piece also defaults `format` to MarkdownV2. Text written by a model
 * almost never escapes MarkdownV2's reserved characters (`.`, `-`, `(`, `!`…),
 * so Telegram rejects it with `400 can't parse entities`. That 400 means
 * nothing was sent, so resending the same text as plain text is safe.
 */

export const TELEGRAM_SLUG = 'telegram-bot';

// BotFather tokens are "<numeric bot id>:<35-char secret>".
const TOKEN_RE = /^\d{5,}:[A-Za-z0-9_-]{30,}$/;

export type TokenCheck = { ok: true; token: string } | { ok: false; reason: string };

/**
 * Clean up common paste mistakes (whitespace, a leading "bot" copied from the
 * API URL) and verify the BotFather token shape. Never echoes the token.
 */
export function checkTelegramToken(raw: string): TokenCheck {
  let token = raw.trim();
  token = token.replace(/^https?:\/\/api\.telegram\.org\//i, '');
  if (/^bot\d+:/i.test(token)) token = token.slice(3);
  token = token.replace(/\/.*$/, '');

  if (TOKEN_RE.test(token)) return { ok: true, token };

  let reason: string;
  if (!token) {
    reason = 'the Telegram credential has no bot token';
  } else if (/^\d+$/.test(token)) {
    reason =
      'the Telegram credential holds a bare number (the bot ID or a chat ID), not the bot token';
  } else if (token.startsWith('@')) {
    reason = "the Telegram credential holds the bot's @username, not the bot token";
  } else {
    reason = 'the Telegram credential does not look like a bot token';
  }
  return {
    ok: false,
    reason:
      `${reason}. Use the full token BotFather gave you when you created the bot ` +
      '(it looks like 123456789:AAH…, a number, a colon, then about 35 letters and digits). ' +
      'Send /token to @BotFather to get it again, then update the Telegram credential.',
  };
}

/** True when Telegram rejected the message text's MarkdownV2/HTML markup. */
export function isTelegramParseError(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : String(err);
  return /can't parse entities/i.test(msg);
}
