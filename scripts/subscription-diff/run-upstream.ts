// Renders every case of matrix.json with upstream's RenderTemplatesService
// and writes the golden outputs the Go test compares against:
//   TZ=UTC UPSTREAM_DIR=... bun scripts/subscription-diff/run-upstream.ts \
//     backend/internal/subtpl/testdata/matrix.json | gzip -9 > backend/internal/subtpl/testdata/golden.json.gz
// Time is pinned to matrix.now and Math.random to 0 so shuffles and random
// picks are deterministic on both sides.
import {
    loadUpstream,
    loadYaml,
    readMatrix,
    type SubscriptionRenderer,
    toUser,
    type UpstreamService,
    upstreamDirectory
} from './load-upstream.ts'

const dir = upstreamDirectory()
const matrix = readMatrix()

const jiti = loadUpstream(dir)
const mod = <T>(p: string) => jiti.import<T>(`${dir}/src/modules/subscription-template/${p}`)
const { load } = await loadYaml(jiti)
const { YAML_MERGE_SCHEMA } = await jiti.import<{ YAML_MERGE_SCHEMA: unknown }>(
    `${dir}/src/common/utils/yaml-merge-schema.util.ts`
)
const { ResolveProxyConfigService } = await mod<{ ResolveProxyConfigService: UpstreamService }>(
    'resolve-proxy/resolve-proxy-config.service.ts'
)
const { XrayGeneratorService } = await mod<{ XrayGeneratorService: UpstreamService }>(
    'generators/xray.generator.service.ts'
)
const { XrayJsonGeneratorService } = await mod<{ XrayJsonGeneratorService: UpstreamService }>(
    'generators/xray-json.generator.service.ts'
)
const { SingBoxGeneratorService } = await mod<{ SingBoxGeneratorService: UpstreamService }>(
    'generators/singbox.generator.service.ts'
)
const { MihomoGeneratorService } = await mod<{ MihomoGeneratorService: UpstreamService }>(
    'generators/mihomo.generator.service.ts'
)
const { ClashGeneratorService } = await mod<{ ClashGeneratorService: UpstreamService }>(
    'generators/clash.generator.service.ts'
)
const { RenderTemplatesService } = await mod<{ RenderTemplatesService: SubscriptionRenderer }>(
    'render-templates.service.ts'
)

const configService = {
    getOrThrow: (key: 'SUB_PUBLIC_DOMAIN') => ({ SUB_PUBLIC_DOMAIN: matrix.subPublicDomain })[key]
}

function templateService(overrides: Record<string, unknown> = {}) {
    const templates = { ...matrix.templates, ...overrides }
    return {
        getCachedTemplateByType(type: string) {
            const raw = templates[type]
            const parsed =
                typeof raw === 'string'
                    ? load(raw, {
                          schema: YAML_MERGE_SCHEMA,
                          maxAliases: -1,
                          maxTotalMergeKeys: -1
                      })
                    : raw
            // Upstream caches templates as JSON.
            return Promise.resolve(JSON.parse(JSON.stringify(parsed)) as unknown)
        }
    }
}

const golden: Record<string, { body: string | null; contentType: string }> = {}
for (const c of matrix.cases) {
    const tpl = templateService(c.templates)
    const render = new RenderTemplatesService(
        new ResolveProxyConfigService(configService),
        new MihomoGeneratorService(tpl),
        new ClashGeneratorService(tpl),
        new XrayGeneratorService(),
        new SingBoxGeneratorService(tpl),
        new XrayJsonGeneratorService(tpl)
    )
    for (const type of c.types) {
        for (const extended of c.extended ?? [false]) {
            for (const ignore of c.ignoreHostXrayJsonTemplate ?? [false]) {
                const indexes = c.hostIndexes ?? matrix.hosts.map((_, i) => i)
                const hosts = indexes.map((i) =>
                    structuredClone({ ...matrix.hosts[i], ...(c.hostPatch?.[i] ?? {}) })
                )
                const settings = { ...matrix.settings, ...(c.settingsPatch ?? {}) }
                const result = await render.generateSubscription({
                    srrContext: {
                        matchedResponseType: type,
                        isExtendedClient: extended,
                        overrideTemplateName: undefined,
                        subscriptionSettings: settings,
                        excludeHostsByTags: c.excludeHostsByTags
                            ? new Set(c.excludeHostsByTags)
                            : undefined,
                        ignoreHostXrayJsonTemplate: ignore
                    },
                    user: toUser({ ...matrix.user, ...(c.userPatch ?? {}) }),
                    hosts,
                    hostsOverrides: c.hostOverrides,
                    fallbackOptions: c.fallback
                })
                golden[`${c.name}/${type}/${extended}/${ignore}`] = {
                    body: result.subscription,
                    contentType: result.contentType
                }
            }
        }
    }
}
console.log(JSON.stringify(golden, null, 1))
