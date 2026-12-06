import { consola } from '@shared/lib/logger'
import { isAxiosError } from 'axios'
import { ZodError, z } from 'zod'

/** Handle request errors */
export function handleRequestError(error: unknown): never {
    if (isAxiosError(error)) {
        const errorData = error.response?.data
        const enhancedError = new Error(errorData?.message || error.message || 'Request failed')
        enhancedError.cause = errorData ?? error
        throw enhancedError
    }

    if (error instanceof ZodError) {
        consola.error(z.treeifyError(error))
    }

    consola.log(error)

    throw error
}
