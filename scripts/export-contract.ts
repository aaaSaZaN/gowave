#!/usr/bin/env bun
// Exports every command from the pinned @remnawave/backend-contract as
// {name, method, path, scope, kind, description} so Go tests can verify parity
// without a JavaScript runtime. Run from the repository root:
//   bun scripts/export-contract.ts > backend/internal/contracts/commands.json
// With --openapi it prints an OpenAPI 3.1 document built from the zod schemas:
//   bun scripts/export-contract.ts --openapi > backend/internal/contracts/openapi.json
import * as contract from '../frontend/node_modules/@remnawave/backend-contract'
import pkg from '../frontend/node_modules/@remnawave/backend-contract/package.json'
import { z } from '../frontend/node_modules/zod'

type Command = {
    TSQ_url: string
    endpointDetails: {
        REQUEST_METHOD: string
        SCOPE?: string
        SCOPE_KIND?: string
        METHOD_DESCRIPTION?: string
        METHOD_LONG_DESCRIPTION?: string
    }
    RequestBodySchema?: z.ZodType
    RequestQuerySchema?: z.ZodType
    ResponseSchema?: z.ZodType
}

type Schema = z.core.JSONSchema.BaseSchema
type Content = { 'application/json': { schema: Schema } }
type Parameter = { name: string; in: 'path' | 'query'; required: boolean; schema: unknown }
type Operation = {
    operationId: string
    summary: string
    tags: (string | undefined)[]
    security: { bearerAuth: string[] }[]
    parameters: Parameter[]
    responses: { default?: { description: string; content?: Content } }
    description?: string
    requestBody?: { required: boolean; content: Content }
}

function main() {
    const definitions = new Map<string, Command>()
    const commands = []
    for (const [name, exported] of Object.entries(contract)) {
        if (
            !name.endsWith('Command') ||
            !exported ||
            typeof exported !== 'object' ||
            !('endpointDetails' in exported) ||
            !exported.endpointDetails
        )
            continue
        const value = exported as Command
        definitions.set(name, value)
        const details = value.endpointDetails
        commands.push({
            name,
            method: String(details.REQUEST_METHOD).toUpperCase(),
            path: value.TSQ_url.replace(/\/+$/, '') || '/',
            scope: details.SCOPE || '',
            kind: details.SCOPE_KIND || '',
            description: details.METHOD_DESCRIPTION || '',
            hasBody: Boolean(value.RequestBodySchema),
            hasQuery: Boolean(value.RequestQuerySchema)
        })
    }
    commands.sort((a, b) => (a.path + a.method).localeCompare(b.path + b.method))

    if (!process.argv.includes('--openapi')) {
        process.stdout.write(`${JSON.stringify({ version: pkg.version, commands }, null, 2)}\n`)
        return
    }

    const toSchema = (schema: z.ZodType, io: 'input' | 'output'): Schema => {
        try {
            const json = z.toJSONSchema(schema, { unrepresentable: 'any', io })
            delete json.$schema
            return json
        } catch {
            return {}
        }
    }
    const paths: Record<string, Record<string, Operation>> = {}
    for (const command of commands) {
        const value = definitions.get(command.name)
        if (!value) throw new Error(`Missing definition for ${command.name}`)
        const openapiPath = command.path.replace(/:(\w+)/g, '{$1}')
        const parameters: Parameter[] = [...command.path.matchAll(/:\w+/g)].map(([name]) => ({
            name: name.slice(1),
            in: 'path',
            required: true,
            schema: { type: 'string' }
        }))
        if (value.RequestQuerySchema) {
            const query = toSchema(value.RequestQuerySchema, 'input')
            for (const [name, schema] of Object.entries(query.properties || {})) {
                parameters.push({
                    name,
                    in: 'query',
                    required: (query.required || []).includes(name),
                    schema
                })
            }
        }
        const operation: Operation = {
            operationId: command.name.replace(/Command$/, ''),
            summary: command.description,
            tags: [command.path.split('/')[2]],
            security: [{ bearerAuth: [] }],
            parameters,
            responses: {}
        }
        if (value.endpointDetails.METHOD_LONG_DESCRIPTION) {
            operation.description = value.endpointDetails.METHOD_LONG_DESCRIPTION
        }
        if (value.RequestBodySchema) {
            operation.requestBody = {
                required: true,
                content: {
                    'application/json': { schema: toSchema(value.RequestBodySchema, 'input') }
                }
            }
        }
        operation.responses.default = value.ResponseSchema
            ? {
                  description: 'Success',
                  content: {
                      'application/json': { schema: toSchema(value.ResponseSchema, 'output') }
                  }
              }
            : { description: 'Success' }
        const methods = paths[openapiPath] ?? {}
        methods[command.method.toLowerCase()] = operation
        paths[openapiPath] = methods
    }
    process.stdout.write(
        `${JSON.stringify({
            openapi: '3.1.0',
            info: { title: 'Gowave API', version: pkg.version },
            paths,
            components: {
                securitySchemes: {
                    bearerAuth: { type: 'http', scheme: 'bearer', bearerFormat: 'JWT' }
                }
            }
        })}\n`
    )
}

main()
