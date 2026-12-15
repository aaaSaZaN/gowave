import assert from 'node:assert/strict'
import { test } from 'node:test'
import { CreateUserCommand } from '@remnawave/backend-contract'
import { extractUserFormError } from './form-values'

void test('extractUserFormError maps invalid username from CreateUserCommand to field and toast message', () => {
    let caught: unknown
    try {
        CreateUserCommand.RequestBodySchema.parse({
            username: 'bad name!',
            expireAt: '2026-12-31T00:00:00.000Z'
        })
    } catch (reason) {
        caught = reason
    }
    const parsed = extractUserFormError(caught, 'Fallback error')
    assert.equal(
        parsed.fieldErrors['username'],
        'Username can only contain letters, numbers, underscores and dashes'
    )
    assert.equal(
        parsed.message,
        'Username can only contain letters, numbers, underscores and dashes'
    )
})

void test('extractUserFormError collects multiple contract field errors and backend error causes', () => {
    let caught: unknown
    try {
        CreateUserCommand.RequestBodySchema.parse({
            username: 'a',
            email: 'not-an-email',
            tag: 'bad-tag',
            expireAt: '2026-12-31T00:00:00.000Z'
        })
    } catch (reason) {
        caught = reason
    }
    const parsed = extractUserFormError(caught, 'Fallback error')
    assert.ok(parsed.fieldErrors['username'])
    assert.ok(parsed.fieldErrors['email'])
    assert.ok(parsed.fieldErrors['tag'])
    assert.ok(parsed.message.includes('\n'))

    const backendError = new Error('Validation failed')
    backendError.cause = {
        errors: [{ path: ['username'], message: 'Username already exists' }]
    }
    assert.deepEqual(extractUserFormError(backendError, 'Fallback error'), {
        fieldErrors: { username: 'Username already exists' },
        message: 'Username already exists'
    })

    assert.deepEqual(extractUserFormError(new Error('Network down'), 'Fallback error'), {
        fieldErrors: {},
        message: 'Network down'
    })

    assert.deepEqual(extractUserFormError(null, 'Fallback error'), {
        fieldErrors: {},
        message: 'Fallback error'
    })
})
