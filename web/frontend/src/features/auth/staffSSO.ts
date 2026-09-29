import { useAuthStore } from './store/authStore';

// TOP: the backend's GET /sso sets the refresh cookie and redirects to "/?sso=1".
// Before the app renders, drop any token left by a previous user on this device and
// exchange the fresh refresh cookie for an access token.
//
// A service worker installed by an older build may still answer the /sso navigation
// with the cached app shell. In that case the ticket is still in the address bar, so
// redeem it with a plain fetch (not a navigation, so the worker lets it through).
export async function completeStaffSSO(): Promise<void> {
    const url = new URL(window.location.href);
    const ticket = url.pathname === '/sso' ? url.searchParams.get('ticket') : null;
    if (!ticket && url.searchParams.get('sso') !== '1') return;

    window.history.replaceState(window.history.state, '', '/');

    const store = useAuthStore.getState();
    store.logout();
    try {
        if (ticket) {
            // The 302 carries Set-Cookie; the browser stores it even for an opaque redirect.
            await fetch(`/sso?ticket=${encodeURIComponent(ticket)}`, { redirect: 'manual', credentials: 'same-origin' });
        }
        const res = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'same-origin' });
        if (!res.ok) return;
        const data = await res.json();
        if (typeof data?.token === 'string' && data.token) {
            store.setToken(data.token);
            store.setRequiresRegistration(false);
        }
    } catch {
        // Fall through to the normal login screen.
    }
}
