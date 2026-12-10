// What pairing reads from the QR code AgentBox shows on the computer
// (internal/daemon/lan.go, addLANPairing): the address the daemon serves
// phones on, over the local network or the Cloudflare tunnel (lantunnel.go),
// with a one-time secret in its fragment, `http://192.168.1.20:7780/#pair=…`.
// The web phone app opens that page; this app posts the secret itself. After
// t3code's apps/mobile/src/features/connection/pairing.ts (parsePairingUrl).

export interface PairingLink {
  // origin is where the daemon answers phones: scheme, host and port.
  origin: string;
  secret: string;
}

// parsePairingLink reads a pairing link, scanned or pasted, or null when it
// isn't one.
export function parsePairingLink(raw: string): PairingLink | null {
  const text = raw.trim();
  let url: URL;
  try {
    url = new URL(text);
  } catch {
    return null;
  }
  // The app's own scheme, so the camera app can open it:
  // `agentbox://pair?origin=http%3A%2F%2F192.168.1.20%3A7780&secret=…`.
  if (url.protocol === 'agentbox:') {
    if (url.hostname !== 'pair') return null;
    const secret = url.searchParams.get('secret');
    const origin = url.searchParams.get('origin');
    if (!secret || !origin) return null;
    try {
      const o = new URL(origin);
      if (o.protocol !== 'http:' && o.protocol !== 'https:') return null;
      return { origin: o.origin, secret };
    } catch {
      return null;
    }
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return null;
  const secret = /(?:^#|&)pair=([^&]+)/.exec(url.hash)?.[1];
  if (!secret) return null;
  return { origin: url.origin, secret: decodeURIComponent(secret) };
}

// isPlainHTTP says the phone talks to the daemon unencrypted: on the local
// network, where the daemon has no certificate. The tunnel is https.
export const isPlainHTTP = (origin: string) => origin.startsWith('http:');
