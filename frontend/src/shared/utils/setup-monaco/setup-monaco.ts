import * as monaco from 'monaco-editor/editor'
import editorWorker from 'monaco-editor/editor/editor.worker?worker'
import 'monaco-editor/features/register.all'
import {
    conf as yamlConf,
    language as yamlLanguage
} from 'monaco-editor/languages/definitions/yaml/yaml'
import jsonWorker from 'monaco-editor/languages/features/json/json.worker?worker'

export { jsonDefaults } from 'monaco-editor/languages/features/json/register'
export { monaco }

import {
    MONACO_LIGHT_THEME_NAME,
    MONACO_THEME_NAME,
    monacoLightTheme,
    monacoTheme
} from '@shared/constants/monaco-theme'

import yamlWorker from './yaml-worker.js?worker'

const createWorkerByLabel = (label?: string): Worker => {
    if (label === 'json') {
        return new jsonWorker()
    }
    if (label === 'yaml') {
        return new yamlWorker()
    }
    return new editorWorker()
}

self.MonacoEnvironment = {
    getWorker(_, label) {
        return createWorkerByLabel(label)
    }
}

interface LegacyWorkerOptions {
    createData?: unknown
    label?: string
    moduleId?: string
}

type WebWorkerOptions = LegacyWorkerOptions | Parameters<typeof monaco.editor.createWebWorker>[0]

const nativeCreateWebWorker = monaco.editor.createWebWorker

monaco.editor.createWebWorker = ((options: WebWorkerOptions) => {
    if ('worker' in options) {
        return nativeCreateWebWorker(options)
    }

    const worker = createWorkerByLabel(options.label)

    worker.postMessage('ignore')
    worker.postMessage(options.createData)

    return nativeCreateWebWorker({ worker })
}) as typeof monaco.editor.createWebWorker

monaco.languages.register({
    id: 'yaml',
    extensions: ['.yaml', '.yml'],
    aliases: ['YAML', 'yaml', 'YML', 'yml'],
    mimetypes: ['application/x-yaml', 'text/x-yaml']
})

monaco.languages.setLanguageConfiguration('yaml', yamlConf)

monaco.languages.setMonarchTokensProvider('yaml', {
    ...yamlLanguage,
    tokenizer: {
        ...yamlLanguage.tokenizer,
        anchor: [[/[&*][^\s,[\]{}]+/, 'namespace']]
    }
})

monaco.languages.register({ id: 'gowave-template' })
monaco.languages.setMonarchTokensProvider('gowave-template', {
    defaultToken: '',
    tokenizer: {
        root: [
            { include: '@actionStart' },
            [/"(?:[^"\\{]|\\.)*"(?=\s*:)/, 'entity'],
            [/"/, 'string', '@quoted'],
            [/-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/, 'constant'],
            [/true|false|null/, 'keyword'],
            [/[{}[\],:]/, 'delimiter']
        ],
        quoted: [
            { include: '@actionStart' },
            [/\\./, 'constant'],
            [/"/, 'string', '@pop'],
            [/[^"\\{]+|\{/, 'string']
        ],
        actionStart: [
            [/\{\{-?\s*\/\*/, 'comment', '@comment'],
            [/\{\{-?/, 'keyword', '@action']
        ],
        comment: [
            [/\*\/\s*-?\}\}/, 'comment', '@pop'],
            [/[^*]+|\*/, 'comment']
        ],
        action: [
            [/-?\}\}/, 'keyword', '@pop'],
            [/"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'/, 'string'],
            [/`/, 'string', '@raw'],
            [/[.$][\w.]*/, 'constant'],
            [/\w+/, 'keyword'],
            [/[|:=(),]/, 'keyword']
        ],
        raw: [
            [/`/, 'string', '@pop'],
            [/[^`]+/, 'string']
        ]
    }
})

monaco.editor.defineTheme(MONACO_THEME_NAME, {
    ...monacoTheme,
    base: 'vs-dark'
})

monaco.editor.defineTheme(MONACO_LIGHT_THEME_NAME, {
    ...monacoLightTheme,
    base: 'vs'
})

monaco.editor.createModel('{}', 'json').dispose()
