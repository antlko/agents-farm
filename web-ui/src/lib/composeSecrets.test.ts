import { plainSecretVariables, reservedSecretName, secretNameFor, secretRefs } from './composeSecrets'

describe('secretRefs', () => {
  it('lists the ${NAME} of project secrets once each, in order, and skips the password, $$ and bad names', () => {
    const text = 'environment:\n  A: ${DB_PASSWORD}\n  B: x-${API_KEY}-${DB_PASSWORD}\n  C: ${FARM_PASSWORD}\n  D: $${NOT_ONE}\n  E: ${lower}\n  F: ${PATH}\n'
    expect(secretRefs(text)).toEqual(['DB_PASSWORD', 'API_KEY'])
    expect(secretRefs('no refs, a $ and ${unclosed')).toEqual([])
  })
  it('knows the names the server reserves', () => {
    expect(reservedSecretName('FARM_TOKEN')).toBe(true)
    expect(reservedSecretName('HTTP_PROXY')).toBe(true)
    expect(reservedSecretName('DB_PASSWORD')).toBe(false)
  })
})

describe('plainSecretVariables', () => {
  it('finds a value written in the text under a name that says secret', () => {
    const text = [
      'services:',
      '  db:',
      '    image: postgres:17',
      '    environment:',
      '      POSTGRES_PASSWORD: hunter2',
      '      API_TOKEN: "abc"',
      '      OK_PASSWORD: ${FARM_PASSWORD}',
      '      FROM_SECRET_KEY: ${MY_KEY}',
      '      POSTGRES_DB: app',
      '    x-farm-env:',
      '      - SERVICE_KEY=abc',
      '    command: --password=x',
    ].join('\n')
    expect(plainSecretVariables(text)).toEqual(['POSTGRES_PASSWORD', 'API_TOKEN', 'SERVICE_KEY'])
  })
  it('suggests a secret name', () => {
    expect(secretNameFor('POSTGRES_PASSWORD')).toBe('POSTGRES_PASSWORD')
    expect(secretNameFor('db.password')).toBe('DB_PASSWORD')
    expect(secretNameFor('FARM_PASSWORD')).toBe('MY_FARM_PASSWORD')
  })
})
