import { parseFormErrors } from '@shared/lib/form-errors'
import { ZodError } from 'zod'

export function textField(data: FormData, name: string): string {
    const value = data.get(name)
    return typeof value === 'string' ? value : ''
}

export function numberField(data: FormData, name: string): number | undefined {
    const value = textField(data, name).trim()
    return value ? Number(value) : undefined
}

export function localDateTime(date: Date): string {
    const local = new Date(date.valueOf() - date.getTimezoneOffset() * 60_000)
    return local.toISOString().slice(0, 16)
}

export function isoDateTime(value: string): string {
    const date = new Date(value)
    if (Number.isNaN(date.valueOf())) throw new Error('Enter a valid expiration date')
    return date.toISOString()
}

function formatFieldIssue(field: string, message: string): string {
    return message.toLowerCase().startsWith(field.toLowerCase()) ? message : `${field}: ${message}`
}

export function extractUserFormError(
    reason: unknown,
    fallback: string
): { fieldErrors: Record<string, string>; message: string } {
    const parsed =
        reason instanceof ZodError
            ? parseFormErrors(reason)
            : reason instanceof Error && reason.cause
              ? parseFormErrors(reason.cause)
              : { fieldErrors: {}, formErrors: [] }

    const lines = [
        ...Object.entries(parsed.fieldErrors).map(([field, text]) => formatFieldIssue(field, text)),
        ...parsed.formErrors
    ]
    if (lines.length > 0) {
        return { fieldErrors: parsed.fieldErrors, message: lines.join('\n') }
    }
    return {
        fieldErrors: {},
        message: reason instanceof Error && reason.message ? reason.message : fallback
    }
}
