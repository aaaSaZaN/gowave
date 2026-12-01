// Replays metric operations on upstream's METRIC_PROVIDERS with prom-client
// and records the exposition text after each snapshot:
//   UPSTREAM_DIR=... bun scripts/subscription-diff/prom-vectors.ts > backend/internal/metrics/testdata/prom-vectors.json
import { createRequire } from 'node:module'
import path from 'node:path'
import { loadUpstream, upstreamDirectory } from './load-upstream.ts'

const dir = upstreamDirectory()
const require = createRequire(path.join(dir, 'package.json'))
type Labels = Record<string, string>
type Metric = {
    name: string
    set(labels: Labels, value: number): void
    inc(labels: Labels, value: number): void
    remove(labels: Labels): void
    reset(): void
}
type Operation =
    | ['snapshot']
    | ['set' | 'inc', string, Labels, number]
    | ['remove', string, Labels]
    | ['reset', string]

const client = require('prom-client') as {
    register: {
        setDefaultLabels(labels: Labels): void
        metrics(): Promise<string>
        contentType: string
    }
}
const jiti = loadUpstream(dir)
const { METRIC_PROVIDERS } = await jiti.import<{
    METRIC_PROVIDERS: { useFactory(config: { customMetricPrefix: string }): Metric }[]
}>(`${dir}/src/scheduler/metrics-providers.ts`)

const metrics = new Map<string, Metric>()
for (const provider of METRIC_PROVIDERS) {
    const metric = provider.useFactory({ customMetricPrefix: 'remnawave' })
    metrics.set(metric.name, metric)
}
client.register.setDefaultLabels({ app: 'remnawave' })

const n1 = '11111111-1111-4111-8111-111111111111'
const n2 = '22222222-2222-4222-8222-222222222222'
const ops: Operation[] = [
    ['snapshot'],
    ['set', 'remnawave_users_status', { status: 'ACTIVE' }, 10],
    ['set', 'remnawave_users_status', { status: 'DISABLED' }, 0],
    ['set', 'remnawave_users_online_stats', { metricType: 'onlineNow' }, 3],
    ['set', 'remnawave_users_total', { type: 'all' }, 10],
    [
        'set',
        'remnawave_node_basic_info',
        {
            node_uuid: n1,
            node_name: 'Node "one"\\path',
            node_country_emoji: '🇩🇪',
            provider_name: 'unknown',
            tags: 'A,B'
        },
        1
    ],
    ['set', 'remnawave_node_status', { node_uuid: n1 }, 1],
    ['set', 'remnawave_node_status', { node_uuid: n2 }, 0],
    ['set', 'remnawave_node_cpu_load_avg_1m', { node_uuid: n1 }, 0.25],
    ['set', 'remnawave_node_uptime_seconds', { node_uuid: n1 }, 12345.67],
    ['set', 'remnawave_node_memory_total_bytes', { node_uuid: n1 }, 17179869184],
    ['inc', 'remnawave_node_inbound_upload_bytes', { node_uuid: n1, tag: 'vless' }, 100],
    ['inc', 'remnawave_node_inbound_upload_bytes', { node_uuid: n1, tag: 'vless' }, 50],
    ['inc', 'remnawave_node_outbound_download_bytes', { tag: 'direct', node_uuid: n2 }, 1e21],
    ['set', 'remnawave_process_rss_bytes', { instance_id: '0', instance_name: 'api' }, 52428800],
    [
        'set',
        'remnawave_node_system_info',
        {
            node_uuid: n1,
            arch: 'x64',
            cpu_model: 'AMD\nEPYC',
            hostname: 'h',
            platform: 'linux',
            release: '6.1',
            version: '#1'
        },
        1
    ],
    ['snapshot'],
    ['set', 'remnawave_node_status', { node_uuid: n1 }, 0],
    ['remove', 'remnawave_node_status', { node_uuid: n1 }],
    ['set', 'remnawave_node_status', { node_uuid: n1 }, 1],
    ['reset', 'remnawave_node_basic_info'],
    ['remove', 'remnawave_node_cpu_load_avg_1m', { node_uuid: 'missing' }],
    ['snapshot']
]

const snapshots = []
for (const [op, name, labels, value] of ops) {
    if (op === 'snapshot') {
        snapshots.push(await client.register.metrics())
        continue
    }
    const metric = metrics.get(name)
    if (!metric) throw new Error(`Unknown metric ${name}`)
    if (op === 'set') metric.set(labels, value)
    else if (op === 'inc') metric.inc(labels, value)
    else if (op === 'remove') metric.remove(labels)
    else if (op === 'reset') metric.reset()
}
console.log(JSON.stringify({ ops, snapshots, contentType: client.register.contentType }, null, 1))
