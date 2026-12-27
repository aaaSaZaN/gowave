import { panelUrl } from '@shared/lib/panel-path'
export const app = {
    name: 'Gowave',
    githubRepo: 'https://github.com/gowave-labs/gowave',
    githubStars: 'https://github.com/gowave-labs/gowave/stargazers',
    githubIssues: 'https://github.com/gowave-labs/gowave/issues',
    githubOrg: 'https://github.com/gowave-labs',
    configEditor: {
        wasmUrl: panelUrl('/assets/checker_bg.wasm'),
        wasmJsUrl: panelUrl('/assets/checker.js'),
        jsonSchemaUrl: panelUrl('/assets/xray.schema.json'),
        jsonSchemaCnUrl: panelUrl('/assets/xray.schema.cn.json')
    },
    templateEditor: {
        singboxJsonSchemaUrl: panelUrl('/assets/singbox.schema.json'),
        mihomoYamlSchemaUrl: panelUrl('/assets/mihomo.schema.json')
    }
}
