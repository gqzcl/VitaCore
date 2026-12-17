// Only the local management UI can opt in to browser persistence.
const storageKey = 'vitacore.admin.apiKey';
const sessionKey = 'vitacore.session.apiKey';
const sourceModeKey = 'vitacore.admin.sourceMode';
const themePrefKey = 'vitacore.themePref';

export type ThemePref = 'auto' | 'day' | 'dream';
export type SourceModePref = 'live' | 'specimen';

export function canRememberCredential(): boolean {
  if (typeof window === 'undefined') return false;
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

export function loadSessionCredential(): string {
  if (!canRememberCredential()) return '';
  try {
    return window.sessionStorage.getItem(sessionKey) ?? '';
  } catch {
    return '';
  }
}

export function saveSessionCredential(key: string): void {
  if (!canRememberCredential()) return;
  try {
    if (key) window.sessionStorage.setItem(sessionKey, key);
    else window.sessionStorage.removeItem(sessionKey);
  } catch {
    // ignore storage errors in restricted contexts
  }
}

export function loadSourceModePref(): SourceModePref | null {
  if (!canRememberCredential()) return null;
  try {
    const v = window.localStorage.getItem(sourceModeKey);
    return v === 'live' || v === 'specimen' ? v : null;
  } catch {
    return null;
  }
}

export function saveSourceModePref(mode: SourceModePref | null): void {
  if (!canRememberCredential()) return;
  try {
    if (mode) window.localStorage.setItem(sourceModeKey, mode);
    else window.localStorage.removeItem(sourceModeKey);
  } catch {
    // ignore storage errors
  }
}

export function loadThemePref(): ThemePref {
  if (typeof window === 'undefined') return 'auto';
  try {
    const v = window.localStorage.getItem(themePrefKey);
    return v === 'day' || v === 'dream' || v === 'auto' ? v : 'auto';
  } catch {
    return 'auto';
  }
}

export function saveThemePref(pref: ThemePref): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(themePrefKey, pref);
  } catch {
    // ignore storage errors
  }
}

// UI hint only. The gateway validates the signed Access assertion on every API call.
export function usesAccessSession(): boolean {
  return typeof document !== 'undefined' && !!document.querySelector('meta[name="pavo-access"][content="owner"]');
}
