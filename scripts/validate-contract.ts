#!/usr/bin/env bun
// Validates responses captured by the Go probe test against the pinned
// @remnawave/backend-contract zod schemas.
//   GOWAVE_PROBE_OUT=/tmp/probe.json go test ./internal/server -run Probe
//   bun scripts/validate-contract.ts /tmp/probe.json
import { readFileSync } from 'node:fs'
import * as contract from '../frontend/node_modules/@remnawave/backend-contract'
import type { ZodType } from '../frontend/node_modules/zod'
import {
    SubscriptionSettingsResponseSchema,
    TestSrrMatcherResponseSchema
} from '../frontend/src/shared/api/schemas/subscription-settings.schema'

type ProbeResult = {
    name: string
    method: string
    path: string
    status: number
    expectedStatus?: number
    body: unknown
}

// Gowave's documented extension makes Response Rules headers objects. Keep all
// other fields checked against the pinned contract through the shared schemas.
const responseSchemas: Record<string, ZodType> = {
    GetSubscriptionSettingsCommand: SubscriptionSettingsResponseSchema,
    UpdateSubscriptionSettingsCommand: SubscriptionSettingsResponseSchema,
    TestSrrMatcherCommand: TestSrrMatcherResponseSchema
}

const file = process.argv[2]
if (!file) throw new Error('Usage: bun scripts/validate-contract.ts <probe.json>')
const results = JSON.parse(readFileSync(file, 'utf8')) as ProbeResult[]
const commands: Record<string, unknown> = contract
let failures = 0
for (const result of results) {
    const command = commands[result.name]
    const label = `${result.method} ${result.path} (${result.name})`
    if (result.expectedStatus && result.status === result.expectedStatus) continue
    if (result.status >= 400) {
        console.log(
            `STATUS ${result.status} ${label}: ${JSON.stringify(result.body).slice(0, 200)}`
        )
        failures++
        continue
    }
    if (!command || typeof command !== 'object') {
        console.log(`UNKNOWN ${label}: command not found in @remnawave/backend-contract`)
        failures++
        continue
    }
    if (!('ResponseSchema' in command)) continue
    const schema = responseSchemas[result.name] ?? (command.ResponseSchema as ZodType | undefined)
    if (!schema) continue
    const parsed = schema.safeParse(result.body)
    if (!parsed.success) {
        failures++
        const issues = parsed.error.issues
            .slice(0, 5)
            .map((issue) => `    ${issue.path.join('.')}: ${issue.message}`)
            .join('\n')
        console.log(`SCHEMA ${label}\n${issues}`)
    }
}
console.log(`${results.length - failures}/${results.length} responses match the contract`)
process.exit(failures ? 1 : 0)
