import { Button } from '@gravity-ui/uikit'

import { AuthLayout } from './AuthLayout'
import { T } from './tokens'

/**
 * The sign-out confirmation, prerendered alongside the login page so the two
 * match. See LoginPage for how the Go template actions get here.
 */
export function LogoutPage() {
    return (
        <AuthLayout heading="Sign out. Are you sure?">
            <form action={`${T.base}/logout`} method="post" className="login-form">
                <input type="hidden" name="_csrf" value={T.csrf} />
                <Button view="action" size="l" type="submit" width="max" qa="logout-submit">
                    Continue
                </Button>
            </form>
        </AuthLayout>
    )
}
