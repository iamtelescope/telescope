import { Flex, Icon, Link, type IconData } from '@gravity-ui/uikit'
import { Key, LogoGithub, Person } from '@gravity-ui/icons'

const OIDC = 'oidc:'

function describe(provider: string): { icon: IconData; text: string } {
    if (provider === 'local') {
        return { icon: Person, text: 'Local' }
    }
    if (provider === 'github') {
        return { icon: LogoGithub, text: 'GitHub' }
    }
    // An OIDC provider is `oidc:<slug>`, the slug of its entry in the server
    // config.
    return { icon: Key, text: provider.startsWith(OIDC) ? `OIDC (${provider.slice(OIDC.length)})` : provider }
}

/**
 * Where an account signs in. A GitHub account links to its profile once a
 * sign-in has told the server its login: the username here may differ from it,
 * and would lead to somebody else.
 */
export function ProviderLabel({ provider, login }: { provider?: string; login?: string }) {
    if (!provider) {
        return <>—</>
    }
    const { icon, text } = describe(provider)
    return (
        <Flex as="span" inline gap="spacing-2" alignItems="center" qa="provider">
            <Icon data={icon} size={14} />
            {text}
            {provider === 'github' && login && (
                <Link href={`https://github.com/${encodeURIComponent(login)}`} target="_blank" qa="provider-profile">
                    {login}
                </Link>
            )}
        </Flex>
    )
}
