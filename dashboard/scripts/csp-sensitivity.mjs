#!/usr/bin/env node
/**
 * Regression-sensitivity check for the CSP smoke suite.
 *
 * Re-runs the smoke harness with the two original defects reintroduced in
 * isolated, test-owned copies and requires the matching browser test to fail.
 * The mutations are never written to the repository sources.
 */
import {spawnSync} from 'node:child_process'
import {dirname, resolve} from 'node:path'
import {fileURLToPath} from 'node:url'

const dashboardRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..')

const scenarios = [
  {
    mutation: 'restore-meta',
    grep: 'alternate panel origin logs in through the canonical API client',
    description: 'restoring the old HTML meta policy must fail the alternate-origin browser login',
  },
  {
    mutation: 'drop-worker-allowance',
    grep: 'registers, activates, and evaluates both pinned compat imports',
    description: 'removing the worker import allowance must fail the configured-worker test',
  },
]

let failed = false
for (const scenario of scenarios) {
  console.log(`\n[csp-sensitivity] ${scenario.description}`)
  const result = spawnSync(
    process.execPath,
    [
      'scripts/csp-smoke.mjs',
      `--mutation=${scenario.mutation}`,
      `--grep=${scenario.grep}`,
      '--project=chromium',
    ],
    {cwd: dashboardRoot, encoding: 'utf8'},
  )
  const output = `${result.stdout ?? ''}${result.stderr ?? ''}`
  process.stdout.write(output)

  if (!output.includes(scenario.grep)) {
    failed = true
    console.error(`[csp-sensitivity] ERROR: the ${scenario.mutation} probe did not run the expected test`)
    continue
  }
  if (result.status === 0) {
    failed = true
    console.error(`[csp-sensitivity] UNEXPECTED PASS: ${scenario.mutation} did not break the test`)
  } else {
    console.log(`[csp-sensitivity] expected failure observed: ${scenario.mutation}`)
  }
}

process.exit(failed ? 1 : 0)