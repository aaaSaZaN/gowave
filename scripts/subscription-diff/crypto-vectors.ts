// Regenerates backend/internal/subtpl/testdata/crypto-vectors.json with the
// upstream helpers (node:crypto + @noble/post-quantum):
//   UPSTREAM_DIR=... bun scripts/subscription-diff/crypto-vectors.ts > backend/internal/subtpl/testdata/crypto-vectors.json
import { randomBytes } from 'node:crypto'
import { loadUpstream, upstreamDirectory } from './load-upstream.ts'

const dir = upstreamDirectory()
const jiti = loadUpstream(dir)
const keys = await jiti.import<{
    resolveInboundAndPublicKey(
        inbounds: { tag: string; streamSettings: { realitySettings: { privateKey: string } } }[]
    ): Promise<Map<string, string>>
    getMlDsa65PublicKey(seed: string): string | null
}>(`${dir}/src/common/helpers/xray-config/resolve-public-key.ts`)
const enc = await jiti.import<{
    generateEncryptionFromDecryption(decryption: string): Promise<{ encryption: string | null }>
}>(`${dir}/src/common/helpers/vless-encryption/generate-encryption-from-decryption.ts`)

type Vector = { in: string; out: string | null }
const out: Record<'x25519' | 'mldsa65' | 'encryption', Vector[]> = {
    x25519: [],
    mldsa65: [],
    encryption: []
}
for (let i = 0; i < 4; i++) {
    const priv = randomBytes(32).toString(i % 2 ? 'base64url' : 'base64')
    const inbound = { tag: 't', streamSettings: { realitySettings: { privateKey: priv } } }
    const map = await keys.resolveInboundAndPublicKey([inbound])
    out.x25519.push({ in: priv, out: map.get('t') ?? null })
    const seed = randomBytes(32).toString('base64')
    out.mldsa65.push({ in: seed, out: keys.getMlDsa65PublicKey(seed) })
}
const x = () => randomBytes(32).toString('base64url')
const m = () => randomBytes(64).toString('base64url')
for (const d of [
    `mlkem768x25519plus.native.600s.${x()}`,
    `mlkem768x25519plus.xorpub.0s.${m()}`,
    `mlkem768x25519plus.random.300-600s.100-111-1111.75-0-111.50-0-3333.${x()}.${m()}`,
    `mlkem768x25519plus.bogus.600s.${x()}`
]) {
    let result: string | null = null
    try {
        result = (await enc.generateEncryptionFromDecryption(d)).encryption
    } catch {
        // Invalid decryption strings are recorded with a null output.
    }
    out.encryption.push({ in: d, out: result })
}
console.log(JSON.stringify(out, null, 1))
