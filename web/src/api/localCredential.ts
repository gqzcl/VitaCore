// Only the local management UI can opt in to browser persistence.
const storageKey = 'vitacore.admin.apiKey';

export function canRememberCredential(): boolean {
  return ['localhost', '127.0.0.1', '[::1]'].includes(window.location.hostname);
}

export function loadRememberedCredential(): string {
  if (!canRememberCredential()) return '';
  try {
    return window.localStorage.getItem(storageKey) ?? '';
  } catch {
    return '';
  }
}

export function saveRememberedCredential(key: string): void {
  if (!canRememberCredential()) return;
  if (key) window.localStorage.setItem(storageKey, key);
  else window.localStorage.removeItem(storageKey);
}
