// Loads upstream TypeScript modules (decorators + tsconfig path
// aliases) through jiti from UPSTREAM_DIR, a checkout of the upstream backend
// at the pinned commit prepared by setup-upstream.sh.
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import path from 'node:path'

type UpstreamLoader = { import<T>(specifier: string): Promise<T> }

export function upstreamDirectory(dir = process.env['UPSTREAM_DIR']) {
    if (!dir) throw new Error('Set UPSTREAM_DIR to the prepared upstream checkout')
    return path.resolve(dir)
}

export function loadUpstream(upstreamDir = upstreamDirectory()) {
    const require = createRequire(path.join(upstreamDir, 'package.json'))
    const { createJiti } = require('jiti') as {
        createJiti(
            filename: string,
            options: {
                interopDefault: boolean
                moduleCache: boolean
                alias: Record<string, string>
            }
        ): UpstreamLoader
    }
    const src = (p: string) => path.join(upstreamDir, p)
    return createJiti(path.join(upstreamDir, 'index.js'), {
        interopDefault: true,
        moduleCache: true,
        alias: {
            '@common': src('src/common'),
            '@integration-modules': src('src/integration-modules'),
            '@modules': src('src/modules'),
            '@libs/contracts': src('libs/contract'),
            '@libs/node-plugins': src('libs/node-plugins'),
            '@libs/subscription-page': src('libs/subscription-page'),
            '@contract': src('libs/contract'),
            '@queue': src('src/queue'),
            '@scheduler': src('src/scheduler')
        }
    })
}

type FixtureUser = {
    id: number
    shortUuid: string
    trafficLimitBytes: number
    telegramId: number | null
    expireAt: string
    createdAt: string
    lastTrafficResetAt: string | null
    usedTrafficBytes: number
    lifetimeUsedTrafficBytes: number
}
type FixtureHost = Record<string, unknown> & { isDisabled: boolean; isHidden: boolean }
type FixtureMatrix = {
    now: string
    subPublicDomain: string
    user: FixtureUser
    settings: Record<string, unknown> & { customRemarks: Record<string, unknown> }
    hosts: FixtureHost[]
    templates: Record<string, unknown>
    cases: {
        name: string
        types: string[]
        extended?: boolean[]
        ignoreHostXrayJsonTemplate?: boolean[]
        templates?: Record<string, unknown>
        hostIndexes?: number[]
        hostPatch?: Record<number, Record<string, unknown>>
        settingsPatch?: Record<string, unknown>
        excludeHostsByTags?: string[]
        userPatch?: Partial<FixtureUser>
        hostOverrides?: unknown
        fallback?: unknown
    }[]
}

export const loadYaml = (jiti: UpstreamLoader) =>
    jiti.import<{
        load(
            source: string,
            options: { schema: unknown; maxAliases: number; maxTotalMergeKeys: number }
        ): unknown
    }>('js-yaml')

export type UpstreamService = new (...dependencies: unknown[]) => unknown
export type SubscriptionRenderer = new (
    ...dependencies: unknown[]
) => {
    generateSubscription(
        options: Record<string, unknown>
    ): Promise<{ subscription: string | null; contentType: string }>
}

export function readMatrix(filename = process.argv[2]) {
    if (!filename) throw new Error('Supply the path to matrix.json')
    const matrix = JSON.parse(readFileSync(filename, 'utf8')) as FixtureMatrix
    const RealDate = Date
    const fixed = new RealDate(matrix.now).getTime()
    globalThis.Date = new Proxy(RealDate, {
        construct(target, args, newTarget) {
            return Reflect.construct(target, args.length ? args : [fixed], newTarget) as Date
        },
        apply() {
            return new RealDate(fixed).toString()
        },
        get(target, property, receiver) {
            if (property === 'now') return () => fixed
            return Reflect.get(target, property, receiver) as unknown
        }
    })
    Math.random = () => 0
    return matrix
}

export function toUser(u: FixtureUser) {
    return {
        ...u,
        id: BigInt(u.id),
        trafficLimitBytes: BigInt(u.trafficLimitBytes),
        telegramId: u.telegramId === null ? null : BigInt(u.telegramId),
        expireAt: new Date(u.expireAt),
        createdAt: new Date(u.createdAt),
        lastTrafficResetAt: u.lastTrafficResetAt ? new Date(u.lastTrafficResetAt) : null,
        userTraffic: {
            usedTrafficBytes: BigInt(u.usedTrafficBytes),
            lifetimeUsedTrafficBytes: BigInt(u.lifetimeUsedTrafficBytes)
        }
    }
}
