export interface Env {
  STATE: KVNamespace;
  ASSETS: Fetcher;
  /** The bearer for `/api/push/*`: the same value as push.token in halcyon's .halcyon/secrets.json. */
  PUSH_TOKEN?: string;
  /** Signs session cookies and passkey challenges. Rotating it signs every browser out; accounts stay. */
  SESSION_KEY?: string;
}
