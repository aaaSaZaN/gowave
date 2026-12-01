import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { build } from 'vite'
import { startSvelteFixture } from './svelte-app-fixture.ts'

type DevToolsTarget = { type: string; webSocketDebuggerUrl: string }
type BrowserRequest =
    | { viewport: { width: number; height: number } }
    | { editorInput: { text: string; x: number; y: number } }
type DevToolsMessage = {
    id: number
    error?: { code: number; message: string }
    result?: { result?: { value?: BrowserRequest | string | null } }
}

// Evaluated through the debugging protocol inside Chromium.
function readBrowserStatus(): BrowserRequest | string | null {
    const { result, editorInput, viewport } = document.body?.dataset ?? {}
    if (result) return `${result}: ${document.body.textContent}`
    if (viewport) {
        delete document.body.dataset['viewport']
        return { viewport: JSON.parse(viewport) as { width: number; height: number } }
    }
    if (!editorInput) return null
    delete document.body.dataset['editorInput']
    return { editorInput: JSON.parse(editorInput) as { text: string; x: number; y: number } }
}

const output = mkdtempSync(join(tmpdir(), 'gowave-browser-'))
let browser: ReturnType<typeof spawn> | undefined
let server: ReturnType<typeof startSvelteFixture>['server'] | undefined
try {
    const root = resolve(import.meta.dirname, '..')
    await build({
        configFile: join(root, 'vite.config.ts'),
        root,
        base: './',
        logLevel: 'error',
        define: {
            __BUILD_ID__: JSON.stringify('browser-test'),
            __DOMAIN_BACKEND__: JSON.stringify(''),
            __DOMAIN_OVERRIDE__: JSON.stringify('0'),
            __TELEGRAM_CHAT_URL__: JSON.stringify('https://t.me/gowave-preview'),
            __NODE_ENV__: JSON.stringify('production')
        },
        build: {
            outDir: output,
            emptyOutDir: true
        }
    })
    const fixture = startSvelteFixture(output)
    server = fixture.server
    const url = fixture.url
    const chromium = spawn(
        process.env['CHROMIUM_BIN'] || 'chromium',
        [
            '--headless',
            '--no-sandbox',
            '--disable-gpu',
            '--window-size=1440,900',
            '--disable-background-networking',
            '--remote-debugging-port=0',
            `--user-data-dir=${join(output, 'profile')}`,
            url
        ],
        { stdio: ['ignore', 'ignore', 'pipe'] }
    )
    browser = chromium
    // Poll through the debugging protocol using real browser time so layout,
    // ResizeObserver and Web Animations all get their normal rendering frames.
    const port = await new Promise<string>((resolve, reject) => {
        let errors = ''
        const timeout = setTimeout(
            () => reject(new Error(errors || 'Chromium startup timed out')),
            10000
        )
        chromium.once('error', (error) => {
            clearTimeout(timeout)
            reject(error)
        })
        chromium.once('exit', () => {
            clearTimeout(timeout)
            reject(new Error(errors || 'Chromium exited'))
        })
        chromium.stderr.on('data', (chunk: Buffer) => {
            errors += String(chunk)
            const match = errors.match(/DevTools listening on ws:\/\/127\.0\.0\.1:(\d+)/)
            if (match?.[1]) {
                clearTimeout(timeout)
                resolve(match[1])
            }
        })
    })
    const response = await fetch(`http://127.0.0.1:${port}/json/list`)
    const pages = (await response.json()) as DevToolsTarget[]
    const page = pages.find((target) => target.type === 'page')
    if (!page) throw new Error('Chromium did not create a page')
    const socket = new WebSocket(page.webSocketDebuggerUrl)
    const result = await new Promise<string>((resolve, reject) => {
        const timeout = setTimeout(() => reject(new Error('Browser smoke tests timed out')), 90000)
        socket.onerror = () => {
            clearTimeout(timeout)
            reject(new Error('Chromium debugging connection failed'))
        }
        const poll = () => {
            if (socket.readyState !== WebSocket.OPEN) return
            socket.send(
                JSON.stringify({
                    id: 1,
                    method: 'Runtime.evaluate',
                    params: {
                        expression: `(${readBrowserStatus.toString()})()`,
                        returnByValue: true
                    }
                })
            )
        }
        socket.onopen = poll
        socket.onmessage = (event) => {
            if (typeof event.data !== 'string') return
            const message = JSON.parse(event.data) as DevToolsMessage
            if (message.id === 2 || message.id === 5) {
                if (message.error) {
                    clearTimeout(timeout)
                    reject(new Error(JSON.stringify(message.error)))
                } else {
                    setTimeout(poll, 50)
                }
                return
            }
            if (message.id === 3 || message.id === 4) return
            if (message.id !== 1) return
            const value = message.result?.result?.value
            if (value && typeof value === 'object' && 'viewport' in value) {
                const { width, height } = value.viewport
                socket.send(
                    JSON.stringify({
                        id: 5,
                        method: 'Emulation.setDeviceMetricsOverride',
                        params: { width, height, deviceScaleFactor: 1, mobile: width < 768 }
                    })
                )
                return
            }
            if (value && typeof value === 'object' && 'editorInput' in value) {
                const { text, x, y } = value.editorInput
                for (const [id, type] of [
                    [3, 'mousePressed'],
                    [4, 'mouseReleased']
                ]) {
                    socket.send(
                        JSON.stringify({
                            id,
                            method: 'Input.dispatchMouseEvent',
                            params: { type, x, y, button: 'left', clickCount: 1 }
                        })
                    )
                }
                socket.send(
                    JSON.stringify({
                        id: 2,
                        method: 'Input.insertText',
                        params: { text }
                    })
                )
                return
            }
            // Chromium may replace the initial execution context while opening the test HTML.
            if (message.error?.code === -32000 || value === null) {
                setTimeout(poll, 50)
                return
            }
            clearTimeout(timeout)
            resolve(typeof value === 'string' && value ? value : JSON.stringify(message))
        }
    }).finally(() => socket.close())
    if (!result.startsWith('passed:')) throw new Error(result)
    process.stdout.write('Svelte browser smoke tests passed\n')
} finally {
    if (browser?.pid !== undefined && browser.exitCode === null && browser.signalCode === null) {
        browser.kill()
        await once(browser, 'exit')
    }
    server?.stop(true)
    rmSync(output, { recursive: true, force: true })
}
