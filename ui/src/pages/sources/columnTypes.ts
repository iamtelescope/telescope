export const COLUMN_TYPES: Record<string, string[]> = {
    clickhouse: [
        'AggregateFunction',
        'Array',
        'Bool',
        'Date',
        'Date32',
        'DateTime',
        'DateTime32',
        'DateTime64',
        'Decimal',
        'Decimal128',
        'Decimal256',
        'Decimal32',
        'Decimal64',
        'Dynamic',
        'Enum',
        'Enum16',
        'Enum8',
        'FixedString',
        'Float32',
        'Float64',
        'IPv4',
        'IPv6',
        'Int128',
        'Int16',
        'Int256',
        'Int32',
        'Int64',
        'Int8',
        'IntervalDay',
        'IntervalHour',
        'IntervalMicrosecond',
        'IntervalMillisecond',
        'IntervalMinute',
        'IntervalMonth',
        'IntervalNanosecond',
        'IntervalQuarter',
        'IntervalSecond',
        'IntervalWeek',
        'IntervalYear',
        'JSON',
        'LineString',
        'LowCardinality',
        'Map',
        'MultiPolygon',
        'Nested',
        'Nothing',
        'Nullable',
        'Object',
        'Point',
        'Polygon',
        'Ring',
        'SimpleAggregateFunction',
        'String',
        'Tuple',
        'UInt128',
        'UInt16',
        'UInt256',
        'UInt32',
        'UInt64',
        'UInt8',
        'UUID',
        'Variant',
        'BIGINT',
        'BIGINT SIGNED',
        'BIGINT UNSIGNED',
        'BINARY',
        'BINARY LARGE OBJECT',
        'BINARY VARYING',
        'BIT',
        'BLOB',
        'BYTE',
        'BYTEA',
        'CHAR',
        'CHAR LARGE OBJECT',
        'CHAR VARYING',
        'CHARACTER',
        'CHARACTER LARGE OBJECT',
        'CHARACTER VARYING',
        'CLOB',
        'DEC',
        'DOUBLE',
        'DOUBLE PRECISION',
        'ENUM',
        'FIXED',
        'FLOAT',
        'GEOMETRY',
        'INET4',
        'INET6',
        'INT',
        'INT SIGNED',
        'INT UNSIGNED',
        'INT1',
        'INT1 SIGNED',
        'INT1 UNSIGNED',
        'INTEGER',
        'INTEGER SIGNED',
        'INTEGER UNSIGNED',
        'LONGBLOB',
        'LONGTEXT',
        'MEDIUMBLOB',
        'MEDIUMINT',
        'MEDIUMINT SIGNED',
        'MEDIUMINT UNSIGNED',
        'MEDIUMTEXT',
        'NATIONAL CHAR',
        'NATIONAL CHAR VARYING',
        'NATIONAL CHARACTER',
        'NATIONAL CHARACTER LARGE OBJECT',
        'NATIONAL CHARACTER VARYING',
        'NCHAR',
        'NCHAR LARGE OBJECT',
        'NCHAR VARYING',
        'NUMERIC',
        'NVARCHAR',
        'REAL',
        'SET',
        'SIGNED',
        'SINGLE',
        'SMALLINT',
        'SMALLINT SIGNED',
        'SMALLINT UNSIGNED',
        'TEXT',
        'TIME',
        'TIMESTAMP',
        'TINYBLOB',
        'TINYINT',
        'TINYINT SIGNED',
        'TINYINT UNSIGNED',
        'TINYTEXT',
        'UNSIGNED',
        'VARBINARY',
        'VARCHAR',
        'VARCHAR2',
        'YEAR',
        'bool',
        'boolean',
    ],
    starrocks: [
        'BIGINT',
        'BIT',
        'BLOB',
        'BOOLEAN',
        'CHAR',
        'DATE',
        'DATETIME',
        'DECIMAL',
        'DOUBLE',
        'FLOAT',
        'INT',
        'LARGEINT',
        'SMALLINT',
        'STRING',
        'TEXT',
        'TIME',
        'TINYINT',
        'VARCHAR',
    ],
    docker: ['datetime', 'string', 'json'],
    kubernetes: ['datetime', 'string', 'json'],
}

export function columnTypesFor(kind: string): string[] {
    return COLUMN_TYPES[kind] ?? []
}

/**
 * The type without its wrappers and parameters, in lower case:
 * `Nullable(DateTime64(9))` is `datetime64`. The same steps as
 * normalizeColumnType in server/internal/domain/sources/validate.go.
 */
export function normalizeColumnType(fullType: string): string {
    let type = fullType.trim().toLowerCase()
    for (;;) {
        const wrapper = ['nullable', 'lowcardinality'].find((w) => type.startsWith(`${w}(`) && type.endsWith(')'))
        if (!wrapper) {
            break
        }
        type = type.slice(wrapper.length + 1, -1).trim()
    }
    const paren = type.indexOf('(')
    return (paren >= 0 ? type.slice(0, paren) : type).trim()
}

const NON_FACET_TYPES = ['json', 'map(', 'map<', 'array(', 'array<', 'struct<', 'object(']

/**
 * Whether a column can be a facet. A Map can, unless its values are lists or
 * JSON: each of its keys is a facet then. The rule of Facetable in
 * server/internal/domain/datasources/facets.go.
 */
export function isFacetable(type: string, jsonstring: boolean): boolean {
    const lower = type
        .trim()
        .toLowerCase()
        .replace(/^map[(<]/, '')
    return !jsonstring && !NON_FACET_TYPES.some((name) => lower.includes(name))
}

/**
 * The types the server takes for the time and the date column of a source.
 * They are the lists of validate.go; a type that is not here would only be
 * offered to be refused on save.
 */
const TIME_COLUMN_TYPES: Record<string, string[]> = {
    clickhouse: ['datetime', 'datetime64', 'uint64', 'int64', 'timestamp'],
    starrocks: ['datetime', 'timestamp', 'uint64', 'int64', 'bigint'],
}

const DATE_COLUMN_TYPES: Record<string, string[]> = {
    clickhouse: ['date', 'date32'],
    starrocks: ['date'],
}

export function isTimeColumnType(kind: string, type: string): boolean {
    return (TIME_COLUMN_TYPES[kind] ?? []).includes(normalizeColumnType(type))
}

export function isDateColumnType(kind: string, type: string): boolean {
    return (DATE_COLUMN_TYPES[kind] ?? []).includes(normalizeColumnType(type))
}
