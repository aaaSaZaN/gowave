import assert from 'node:assert/strict'
import { test } from 'node:test'

import { readSnowfallPreference, SNOWFALL_KEY } from './snowfall-preference'

test('snowfall defaults to on in December, January and February in local time', () => {
    const empty = { getItem: () => null }
    for (const [month, enabled] of [
        [0, true],
        [1, true],
        [2, false],
        [10, false],
        [11, true]
    ] as const) {
        assert.equal(readSnowfallPreference(new Date(2026, month, 1), empty), enabled)
    }
})

test('an explicit snowfall preference overrides the seasonal default', () => {
    const winter = new Date(2026, 11, 1)
    const summer = new Date(2026, 6, 1)
    assert.equal(
        readSnowfallPreference(winter, {
            getItem(key) {
                assert.equal(key, SNOWFALL_KEY)
                return 'false'
            }
        }),
        false
    )
    assert.equal(readSnowfallPreference(summer, { getItem: () => 'true' }), true)
})

test('invalid or blocked storage falls back to the season', () => {
    const winter = new Date(2026, 11, 1)
    assert.equal(readSnowfallPreference(winter, { getItem: () => 'invalid' }), true)
    assert.equal(
        readSnowfallPreference(winter, {
            getItem() {
                throw new Error('Storage unavailable')
            }
        }),
        true
    )
})
