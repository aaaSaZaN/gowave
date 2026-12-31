import assert from 'node:assert/strict'
import { test } from 'node:test'
import { formatConfig } from './mask-config'

test('profile preview hides credentials until explicitly revealed without changing the source', () => {
    const config = {
        inbounds: [
            {
                tag: 'DE',
                settings: { clients: [{ id: 'secret-id' }] },
                streamSettings: {
                    realitySettings: { privateKey: 'secret-key', shortIds: ['secret-short'] }
                }
            }
        ],
        outbounds: [{ settings: { password: 'secret-password', pre_shared_key: 'secret-psk' } }]
    }
    const preview = formatConfig(config)
    assert.ok(preview.includes('DE'))
    assert.ok(!preview.includes('secret-'))
    assert.deepEqual(JSON.parse(formatConfig(config, true)), config)
})
