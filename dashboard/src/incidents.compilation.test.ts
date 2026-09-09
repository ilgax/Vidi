import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import ts from 'typescript'
import { ref } from 'vue'
import { parse, compileTemplate } from '@vue/compiler-sfc'

const filename = new URL('./views/IncidentsView.vue', import.meta.url).pathname
const source = readFileSync(
  new URL('./views/IncidentsView.vue', import.meta.url),
  'utf8',
)
describe('incident view production template', () => {
  it('compiles every template expression through the Vue production compiler', () => {
    const { descriptor } = parse(source)
    const compiled = compileTemplate({
      source: descriptor.template!.content,
      filename,
      id: 'incident-regression',
      isProd: true,
    })
    expect(compiled.errors).toEqual([])
  })
})

it('submits newly edited filters on page zero and ignores stale request results', async () => {
  const { descriptor } = parse(source)
  const script = ts.createSourceFile(
    'view.ts',
    descriptor.scriptSetup!.content,
    ts.ScriptTarget.Latest,
    true,
    ts.ScriptKind.TS,
  )
  const functions = script.statements
    .filter(
      (node) =>
        ts.isFunctionDeclaration(node) &&
        ['load', 'applyFilters', 'changePage'].includes(node.name?.text ?? ''),
    )
    .map((node) => node.getText(script))
    .join('\n')
  const state = {
    offset: ref(100),
    loading: ref(false),
    error: ref(''),
    filters: ref({ search: 'new student' }),
    view: ref('history'),
    from: ref(''),
    to: ref(''),
    endpoint: ref('/teacher/incidents'),
    items: ref([]),
    hasMore: ref(false),
  }
  const requests: {
    params: Record<string, unknown>
    resolve: (value: unknown) => void
  }[] = []
  const api = {
    get: (_url: string, { params }: { params: Record<string, unknown> }) =>
      new Promise((resolve) => requests.push({ params, resolve })),
  }
  const code = ts.transpile(functions, { target: ts.ScriptTarget.ES2022 })
  const handlers = new Function(
    'state',
    'api',
    `const {${Object.keys(state).join(',')}} = state; let generation=0; let appliedParams={}; const t=x=>x; ${code}; return {applyFilters,load,changePage}`,
  )(state, api)
  handlers.applyFilters()
  expect(state.offset.value).toBe(0)
  expect(requests[0]!.params).toMatchObject({
    offset: 0,
    search: 'new student',
    limit: 50,
  })
  state.filters.value.search = 'newer student'
  handlers.applyFilters()
  requests[1]!.resolve({
    data: { data: { items: [{ id: 'new' }], has_more: false } },
  })
  await Promise.resolve()
  requests[0]!.resolve({
    data: { data: { items: [{ id: 'stale' }], has_more: true } },
  })
  await Promise.resolve()
  expect(state.items.value).toEqual([{ id: 'new' }])
  expect(state.hasMore.value).toBe(false)
})

for (const name of [
  'IncidentBadge',
  'IncidentSummary',
  'LegacyIncidentHistory',
  'IOSCompliancePanel',
]) {
  it(`compiles the ${name} template in production mode`, () => {
    const file = new URL(`./components/${name}.vue`, import.meta.url)
    const { descriptor } = parse(readFileSync(file, 'utf8'))
    expect(
      compileTemplate({
        source: descriptor.template!.content,
        filename: file.pathname,
        id: name,
        isProd: true,
      }).errors,
    ).toEqual([])
  })
}
