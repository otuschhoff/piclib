import {APIError, type ChangeDirection, type ChangeReceipt} from './api';

export function changeShortcut(event: KeyboardEvent): ChangeDirection | undefined {
  if (event.defaultPrevented || event.isComposing || event.repeat || event.altKey || event.metaKey === event.ctrlKey) return;
  const editor = 'input,textarea,select,[contenteditable]:not([contenteditable="false"]),[role="textbox"]';
  if (event.composedPath().some(target => typeof Element !== 'undefined' && target instanceof Element && target.matches(editor))) return;
  const key = event.key.toLowerCase();
  if (key === 'z') return event.shiftKey ? 'redo' : 'undo';
  if (key === 'y' && event.ctrlKey && !event.shiftKey) return 'redo';
}

export function changeFailure(cause: unknown): string {
  const detail = cause instanceof Error ? cause.message : String(cause);
  return cause instanceof APIError && cause.status === 409
    ? `Conflict: ${detail} Review the latest changes before trying again.`
    : detail;
}

export function changeOutcome(action: string, receipt: ChangeReceipt): string {
  return `${action}: ${receipt.changed} changed, ${receipt.skipped} skipped.`;
}
