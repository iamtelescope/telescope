import { createToken, deleteTokens, listTokens } from '@/api/apitokens'
import { TokensPanel } from '@/components/tokens/TokensPanel'

export function ApiKeysSettings() {
    return (
        <TokensPanel
            table="api-tokens"
            qa="api-tokens-table"
            owner="you"
            editable
            list={listTokens}
            create={createToken}
            remove={deleteTokens}
        />
    )
}
