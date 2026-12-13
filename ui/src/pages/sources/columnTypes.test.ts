import { describe, expect, it } from 'vitest'

import { isDateColumnType, isTimeColumnType, normalizeColumnType } from './columnTypes'

describe('normalizeColumnType', () => {
    it('drops wrappers, parameters and case', () => {
        expect(normalizeColumnType('Nullable(DateTime64(9))')).toBe('datetime64')
        expect(normalizeColumnType('LowCardinality(Nullable(String))')).toBe('string')
        expect(normalizeColumnType(' BIGINT ')).toBe('bigint')
        expect(normalizeColumnType("DateTime('UTC')")).toBe('datetime')
    })
})

describe('the time column of a source', () => {
    it('takes a StarRocks BIGINT, which holds milliseconds', () => {
        expect(isTimeColumnType('starrocks', 'BIGINT')).toBe(true)
        expect(isTimeColumnType('starrocks', 'bigint(20)')).toBe(true)
        expect(isTimeColumnType('starrocks', 'DATETIME')).toBe(true)
    })

    it('takes the ClickHouse time types, wrapped or not', () => {
        expect(isTimeColumnType('clickhouse', 'DateTime64(9)')).toBe(true)
        expect(isTimeColumnType('clickhouse', 'Nullable(DateTime)')).toBe(true)
        expect(isTimeColumnType('clickhouse', 'UInt64')).toBe(true)
        expect(isTimeColumnType('clickhouse', 'Int64')).toBe(true)
    })

    it('refuses what the server refuses', () => {
        expect(isTimeColumnType('clickhouse', 'BIGINT')).toBe(false)
        expect(isTimeColumnType('clickhouse', 'Date')).toBe(false)
        expect(isTimeColumnType('clickhouse', 'Map(String, DateTime)')).toBe(false)
        expect(isTimeColumnType('starrocks', 'INT')).toBe(false)
        expect(isTimeColumnType('starrocks', 'VARCHAR(64)')).toBe(false)
        expect(isTimeColumnType('docker', 'datetime')).toBe(false)
    })
})

describe('the date column of a source', () => {
    it('takes a date and not a time', () => {
        expect(isDateColumnType('clickhouse', 'Date32')).toBe(true)
        expect(isDateColumnType('clickhouse', 'DateTime')).toBe(false)
        expect(isDateColumnType('starrocks', 'DATE')).toBe(true)
        expect(isDateColumnType('starrocks', 'DATETIME')).toBe(false)
    })
})
