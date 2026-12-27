import { tr } from './i18n'
// Thin wrappers around the WebAuthn browser API. The server sends options in
// the standard JSON form (binary fields as base64url); browsers that lack
// the JSON helpers get a manual conversion.

type Json = Record<string, unknown>

const b64u = {
  decode(s: string): ArrayBuffer {
    const bin = atob(s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4))
    const out = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
    return out.buffer
  },
  encode(buf: ArrayBuffer | ArrayBufferView): string {
    const bytes = buf instanceof ArrayBuffer ? new Uint8Array(buf) : new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength)
    let s = ''
    for (const b of bytes) s += String.fromCharCode(b)
    return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  },
}

type PKC = typeof PublicKeyCredential & {
  parseCreationOptionsFromJSON?: (o: Json) => PublicKeyCredentialCreationOptions
  parseRequestOptionsFromJSON?: (o: Json) => PublicKeyCredentialRequestOptions
}

export const passkeysSupported = () => typeof window !== 'undefined' && 'PublicKeyCredential' in window && window.isSecureContext

function decodeDescriptors(list: unknown) {
  return ((list as Json[] | undefined) ?? []).map((c) => ({ ...c, id: b64u.decode(c.id as string) })) as PublicKeyCredentialDescriptor[]
}

function toJSON(cred: PublicKeyCredential): Json {
  const c = cred as unknown as { toJSON?: () => Json }
  if (typeof c.toJSON === 'function') {
    try {
      return c.toJSON()
    } catch {
      // some password managers return objects whose toJSON throws
    }
  }
  const r = cred.response as AuthenticatorAttestationResponse & AuthenticatorAssertionResponse
  const response: Json = { clientDataJSON: b64u.encode(r.clientDataJSON) }
  if ('attestationObject' in r && r.attestationObject) {
    response.attestationObject = b64u.encode(r.attestationObject)
    response.transports = r.getTransports?.() ?? []
  }
  if ('authenticatorData' in r && r.authenticatorData) {
    response.authenticatorData = b64u.encode(r.authenticatorData)
    response.signature = b64u.encode(r.signature)
    if (r.userHandle) response.userHandle = b64u.encode(r.userHandle)
  }
  return {
    id: cred.id,
    rawId: b64u.encode(cred.rawId),
    type: cred.type,
    response,
    clientExtensionResults: cred.getClientExtensionResults(),
    authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
  }
}

export async function createPasskey(options: { publicKey: unknown }): Promise<Json> {
  const o = options.publicKey as Json
  const P = PublicKeyCredential as PKC
  const publicKey: PublicKeyCredentialCreationOptions = P.parseCreationOptionsFromJSON
    ? P.parseCreationOptionsFromJSON(o)
    : ({
        ...o,
        challenge: b64u.decode(o.challenge as string),
        user: { ...(o.user as Json), id: b64u.decode((o.user as Json).id as string) },
        excludeCredentials: decodeDescriptors(o.excludeCredentials),
      } as unknown as PublicKeyCredentialCreationOptions)
  const cred = (await navigator.credentials.create({ publicKey })) as PublicKeyCredential | null
  if (!cred) throw new Error(tr('No passkey was created.'))
  return toJSON(cred)
}

export async function getPasskey(options: { publicKey: unknown }, signal?: AbortSignal): Promise<Json> {
  const o = options.publicKey as Json
  const P = PublicKeyCredential as PKC
  const publicKey: PublicKeyCredentialRequestOptions = P.parseRequestOptionsFromJSON
    ? P.parseRequestOptionsFromJSON(o)
    : ({
        ...o,
        challenge: b64u.decode(o.challenge as string),
        allowCredentials: decodeDescriptors(o.allowCredentials),
      } as unknown as PublicKeyCredentialRequestOptions)
  const cred = (await navigator.credentials.get({ publicKey, signal })) as PublicKeyCredential | null
  if (!cred) throw new Error(tr('No passkey was chosen.'))
  return toJSON(cred)
}

// A cancelled or timed-out browser prompt is not worth an error message.
export const cancelled = (e: unknown) => e instanceof DOMException && (e.name === 'NotAllowedError' || e.name === 'AbortError')
