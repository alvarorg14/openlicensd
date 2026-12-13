import { spawnSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { delimiter } from 'node:path'
import { fileURLToPath } from 'node:url'

const checkerModules = fileURLToPath(new URL('../typecheck/node_modules', import.meta.url))
const nuxt = fileURLToPath(new URL('../node_modules/nuxt/bin/nuxt.mjs', import.meta.url))
const applicationTypeScript = JSON.parse(readFileSync(new URL('../node_modules/typescript/package.json', import.meta.url), 'utf8')).version
const bridgeVersion = JSON.parse(readFileSync(new URL('../typecheck/node_modules/typescript/package.json', import.meta.url), 'utf8')).version
const checkerTypeScript = bridgeVersion.match(/\.tsgo\.(\d+\.\d+\.\d+)$/)?.[1]
if (checkerTypeScript !== applicationTypeScript) {
  console.error(`TypeScript ${applicationTypeScript} does not match the type checker engine ${checkerTypeScript ?? 'unknown'}; update the bridge together with TypeScript.`)
  process.exit(1)
}
const nodePath = [checkerModules, process.env.NODE_PATH].filter(Boolean).join(delimiter)
const result = spawnSync(process.execPath, [nuxt, 'typecheck'], {
  stdio: 'inherit',
  env: { ...process.env, NODE_PATH: nodePath }
})

if (result.error) {
  console.error(result.error)
}
process.exit(result.status ?? 1)
