import { ZodError } from 'zod'

export function fieldError(error: Error | null): string | undefined {
    return error instanceof ZodError ? (error.issues[0]?.message ?? error.message) : error?.message
}
