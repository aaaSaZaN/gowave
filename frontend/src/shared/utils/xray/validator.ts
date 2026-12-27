import { fetchWithProgress } from '@shared/utils/fetch-with-progress'
import { app } from 'src/config'

type ValidatorState =
    | { status: 'idle' }
    | { status: 'loading'; progress: number }
    | { status: 'ready' }
    | { status: 'failed'; error: string }

interface Checker {
    default(options: { module_or_path: ArrayBuffer }): Promise<unknown>
    validate(config: string): string
    schema(): string
}

const listeners = new Set<(state: ValidatorState) => void>()
let state: ValidatorState = { status: 'idle' }
let startup: Promise<void> | undefined
let checker: Checker | undefined

function publish(value: ValidatorState): void {
    state = value
    for (const listener of listeners) listener(state)
}

function fail(reason: unknown): void {
    const error = reason instanceof Error ? reason.message : String(reason)
    publish({ status: 'failed', error })
}

async function initialize(): Promise<void> {
    const module: Checker = await import(/* @vite-ignore */ app.configEditor.wasmJsUrl)
    const bytes = await fetchWithProgress(app.configEditor.wasmUrl, (progress) => {
        publish({ status: 'loading', progress })
    })
    await module.default({ module_or_path: bytes })
    checker = module
    publish({ status: 'ready' })
}

export function getXrayChecker(): Checker {
    if (!checker) throw new Error('Xray validator is unavailable')
    return checker
}

export function getXrayValidatorState(): ValidatorState {
    return state
}

export function subscribeXrayValidator(listener: (value: ValidatorState) => void): () => void {
    listeners.add(listener)
    listener(state)
    return () => {
        listeners.delete(listener)
    }
}

export function startXrayValidator(): void {
    if (startup || state.status === 'ready') return
    publish({ status: 'loading', progress: 0 })
    startup = initialize()
        .catch(fail)
        .finally(() => {
            startup = undefined
        })
}
