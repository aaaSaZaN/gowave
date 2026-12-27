// Shared frontend/API schema regressions. Run with Bun from the repository root.
import assert from 'node:assert/strict'
import {
    ResponseRulesConfigSchema,
    UpdateSubscriptionSettingsBodySchema
} from '../../frontend/src/shared/api/schemas/subscription-settings.schema'

const config = (headers: unknown) => ({
    version: '1',
    rules: [
        {
            name: 'headers',
            enabled: true,
            operator: 'AND',
            conditions: [],
            responseType: 'XRAY_BASE64',
            responseModifications: { headers }
        }
    ]
})
const parsedHeaders = (input: unknown) =>
    ResponseRulesConfigSchema.parse(config(input)).rules[0]?.responseModifications?.headers

assert.deepEqual(parsedHeaders({ 'X-Test': 'value' }), { 'X-Test': 'value' })
assert.deepEqual(parsedHeaders([{ key: 'X-Test', value: 'value' }]), { 'X-Test': 'value' })
assert.deepEqual(
    parsedHeaders([
        { key: 'X-Test', value: 'first' },
        { key: 'x-test', value: 'second' },
        { key: 'X-Test', value: 'last' }
    ]),
    { 'X-Test': 'last' }
)
assert.deepEqual(parsedHeaders([]), {})
assert.deepEqual(parsedHeaders({}), {})
const prototypeHeader = parsedHeaders(JSON.parse('{"__proto__":"value"}'))
assert.ok(prototypeHeader)
assert.equal(Object.getPrototypeOf(prototypeHeader), Object.prototype)

for (const headers of [
    { 'bad header': 'value' },
    { 'X-Test': 1 },
    [{ key: 'X-Test' }],
    'invalid'
]) {
    assert.equal(ResponseRulesConfigSchema.safeParse(config(headers)).success, false)
}

const saved = UpdateSubscriptionSettingsBodySchema.parse({
    uuid: '11111111-1111-4111-8111-111111111111',
    responseRules: config([{ key: 'X-Test', value: 'value' }])
})
assert.deepEqual(saved.responseRules?.rules[0]?.responseModifications?.headers, {
    'X-Test': 'value'
})

for (const xrayJsonFormat of ['json', 'json-old', 'unknown']) {
    const rule = {
        ...config({}).rules[0],
        responseType: 'XRAY_JSON',
        responseModifications: { xrayJsonFormat }
    }
    const result = ResponseRulesConfigSchema.safeParse({ version: '1', rules: [rule] })
    if (xrayJsonFormat === 'unknown') {
        assert.equal(result.success, false)
    } else {
        assert.equal(result.data?.rules[0]?.responseModifications?.xrayJsonFormat, xrayJsonFormat)
    }
}

const schema = ResponseRulesConfigSchema.toJSONSchema({ target: 'draft-07', io: 'input' })
const rules = schema.properties?.['rules']
assert.ok(rules && typeof rules === 'object' && rules.items && !Array.isArray(rules.items))
const rule = rules.items
assert.ok(typeof rule === 'object')
const modifications = rule.properties?.['responseModifications']
assert.ok(modifications && typeof modifications === 'object')
const format = modifications.properties?.['xrayJsonFormat']
assert.ok(format && typeof format === 'object')
assert.deepEqual(format.enum, ['json', 'json-old'])
const headers = modifications.properties?.['headers']
assert.ok(headers && typeof headers === 'object')
assert.equal(headers.anyOf?.[0]?.type, 'object')
assert.equal(headers.anyOf?.[1]?.type, 'array')
assert.equal(headers.anyOf?.[1]?.deprecated, true)
assert.deepEqual(headers['defaultSnippets'], [
    { label: 'Add custom header', body: { 'X-Custom-Header': 'CustomValue' } }
])
const snippets = rule['defaultSnippets'] as {
    body: { responseModifications: { headers: unknown } }
}[]
assert.deepEqual(snippets[0]?.body.responseModifications.headers, {})
process.stdout.write('Response Rules header schema checks passed\n')
