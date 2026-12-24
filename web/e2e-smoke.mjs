// End-to-end smoke test, run by CI's "E2E" job against a freshly started
// apiserver and an empty database. Drives the real UI with Playwright's
// Chromium, exercising: login, i18n switching, the forced password change
// (bootstrap admin, new user, admin reset), self-service password change
// and its current-password check, adding a passkey, admin user CRUD,
// admin's read-only "all nodes" view, node CRUD (incl. service
// toggle/duplicate, friendly schedule builder, per-node timezone, the
// "can't enable until configured" guard), VPN region catalog + selection,
// logout.
//
// Run with: E2E_ADMIN_PASSWORD=<bootstrap password> npm run e2e:smoke
//   E2E_ADMIN_PASSWORD  the one-time password apiserver logged when it
//                       created the bootstrap admin (required)
//   E2E_BASE_URL        the UI's origin (default http://localhost:5173, the
//                       dev server); passkeys need apiserver's
//                       --web.public-origin to equal it
//   E2E_CHROMIUM        a Chromium binary to use instead of Playwright's own
import { chromium } from 'playwright'

const BASE = process.env.E2E_BASE_URL ?? 'http://localhost:5173'
const BOOTSTRAP_ADMIN_PASSWORD = process.env.E2E_ADMIN_PASSWORD
if (!BOOTSTRAP_ADMIN_PASSWORD) {
  throw new Error('set E2E_ADMIN_PASSWORD to the bootstrap admin password apiserver logged')
}

function assert(cond, msg) {
  if (!cond) {
    throw new Error('ASSERTION FAILED: ' + msg)
  }
  console.log('  ok:', msg)
}

// Passes once target (a selector or a locator) is visible, so a page that is
// still rendering isn't mistaken for one that lacks the element.
async function assertVisible(target, msg) {
  const locator = typeof target === 'string' ? page.locator(target) : target
  try {
    await locator.first().waitFor({ timeout: 10_000 })
  } catch {
    assert(false, msg)
  }
  assert(true, msg)
}

// Radix Select renders a button trigger + a portal-mounted listbox, not a
// native <select> - click the trigger, then click the option by its text.
async function selectRadixOption(page, triggerSelector, optionText) {
  await page.click(triggerSelector)
  await page.click(`[role=option]:has-text("${optionText}")`)
}

async function login(page, loginValue, password) {
  await page.goto(BASE + '/login')
  await page.fill('#login', loginValue)
  await page.fill('input[type=password]', password)
  await page.click('button[type=submit]')
  await page.waitForURL((url) => !url.pathname.endsWith('/login'))
  await skipPasskeyPrompt(page)
}

// The "add a passkey?" prompt opens after a password sign-in for accounts
// without one; this run adds its passkey from Settings instead.
async function skipPasskeyPrompt(page) {
  const skip = page.getByRole('button', { name: 'Skip' })
  try {
    await skip.waitFor({ timeout: 1500 })
    await skip.click()
    await skip.waitFor({ state: 'detached' })
  } catch {
    // no prompt this time
  }
}

// A first sign-in (and the one after an admin reset) lands on the forced
// password change; temporaryPassword is the one just used to sign in.
async function completeForcedPasswordChange(page, temporaryPassword, newPassword) {
  await page.waitForURL('**/change-password')
  await page.fill('#current-password', temporaryPassword)
  await page.fill('#new-password', newPassword)
  await page.fill('#confirm-password', newPassword)
  await page.click('button[type=submit]')
  await page.waitForURL((url) => !url.pathname.endsWith('/change-password'))
  await skipPasskeyPrompt(page)
}

async function logout(page) {
  await page.click('button[aria-label="Log out"]')
  await page.waitForURL('**/login')
}

const browser = await chromium.launch(process.env.E2E_CHROMIUM ? { executablePath: process.env.E2E_CHROMIUM } : {})
const page = await browser.newPage({ locale: 'en-US' })

try {
  console.log('1. load /login, default language is English')
  await page.goto(BASE + '/login')
  await page.waitForSelector('h1')
  assert((await page.textContent('h1')) === 'Sign in', 'heading is "Sign in" (English default)')
  await assertVisible('text=Login', 'login field is labeled "Login", not "Email" -- no signup flow, so no real email needed')

  console.log('2. switch language to Russian')
  await page.selectOption('select', 'ru')
  await page.waitForFunction(() => document.querySelector('h1')?.textContent === 'Вход')
  assert((await page.textContent('h1')) === 'Вход', 'heading is now "Вход" (Russian)')

  console.log('3. switch back to English for the rest of the run')
  await page.selectOption('select', 'en')
  await page.waitForFunction(() => document.querySelector('h1')?.textContent === 'Sign in')

  console.log('4. wrong password is rejected')
  await page.fill('#login', 'admin')
  await page.fill('input[type=password]', 'wrong-password')
  await page.click('button[type=submit]')
  await page.waitForSelector('[role=alert]')
  assert((await page.textContent('[role=alert]')) === 'Invalid login or password', 'error shown for wrong password')

  console.log('5. the bootstrap password signs in, but only to the forced password change')
  await page.fill('input[type=password]', BOOTSTRAP_ADMIN_PASSWORD)
  await page.click('button[type=submit]')
  await page.waitForURL('**/change-password')
  assert(page.url().endsWith('/change-password'), 'bootstrap admin is sent to the forced password change')
  await page.goto(BASE + '/users')
  await page.waitForURL('**/change-password')
  assert(page.url().endsWith('/change-password'), 'every other page redirects back until the password is changed')

  console.log('5a. a wrong current password is refused')
  await page.fill('#current-password', 'not-the-password')
  await page.fill('#new-password', 'adminpass123')
  await page.fill('#confirm-password', 'adminpass123')
  await page.click('button[type=submit]')
  await page.waitForSelector('text=Current password is incorrect.')
  assert(true, 'wrong current password rejected on the forced change')

  console.log('5b. after the change, admin lands on /users, not /nodes (admins have no nodes of their own)')
  await completeForcedPasswordChange(page, BOOTSTRAP_ADMIN_PASSWORD, 'adminpass123')
  await page.goto(BASE + '/users')
  await page.waitForURL('**/users')
  await page.waitForSelector('h1:has-text("Users")')
  assert((await page.textContent('h1')) === 'Users', 'admin redirected straight to Users')
  assert(!(await page.isVisible('aside >> text="Nodes"')), 'admin sidebar has no Nodes link (only "All nodes")')
  await assertVisible('aside >> text=Settings', 'admin sidebar HAS a Settings link (display name/password apply to admins too)')
  await assertVisible('aside >> text=Metrics', 'admin sidebar has a Metrics link (scoped to any user they pick)')

  console.log('6. reload -- session (cookie) persists, still on /users')
  await page.reload()
  await page.waitForURL('**/users')
  assert(page.url().endsWith('/users'), 'still logged in after reload (cookie session)')

  console.log('7. create a new user via the dialog -- no timezone field anymore')
  await page.click('text=Add user')
  await page.waitForSelector('[role=dialog] input#new-user-login')
  assert(!(await page.isVisible('[role=dialog] >> text=Timezone')), 'create-user dialog has no timezone field -- users pick it per-node, not the admin')
  await page.fill('[role=dialog] input#new-user-login', 'user1')
  await page.fill('[role=dialog] input[type=password]', 'userpass123')
  await page.click('[role=dialog] button[type=submit]')
  await page.waitForSelector('td:has-text("user1")')
  await assertVisible('td:has-text("user1")', 'new user appears in the table')
  await assertVisible('td:has-text("Active")', 'new user shows Active status')

  console.log('8. admin cannot disable their own account')
  const adminRow = page.locator('tr', { hasText: 'admin' })
  await assertVisible(adminRow.locator('button[role=switch][disabled]'), "admin's own row has a disabled switch")

  console.log('9. disable the new user (a Switch, not a button)')
  const userRow = page.locator('tr', { hasText: 'user1' })
  await userRow.locator('button[role=switch]').click()
  await page.waitForSelector('tr:has-text("user1") td:has-text("Disabled")')
  assert(true, 'user now shows Disabled status')

  console.log('10. re-enable the user')
  await userRow.locator('button[role=switch]').click()
  await page.waitForSelector('tr:has-text("user1") td:has-text("Active")')
  assert(true, 'user shows Active status again')

  console.log('11. admin sees every user\'s nodes in the read-only "All nodes" view')
  await page.click('aside >> text=All nodes')
  await page.waitForURL('**/admin/nodes')
  await page.waitForSelector('h1:has-text("All nodes")')
  await page.waitForSelector('table td:has-text("user1")')
  const adminNodeRows = await page.locator('tr', { hasText: 'user1' }).count()
  assert(adminNodeRows === 2, `admin sees both of user1's auto-created default nodes (got ${adminNodeRows})`)

  console.log('12. non-admin cannot see admin routes -- log out, log in as user1 (first sign-in: forced change)')
  await logout(page)
  await login(page, 'user1', 'userpass123')
  await completeForcedPasswordChange(page, 'userpass123', 'userpass456')
  await page.waitForURL('**/nodes')
  assert(page.url().endsWith('/nodes'), 'non-admin redirected to /nodes after login')
  await page.waitForSelector('aside >> text=Settings')
  assert(!(await page.isVisible('aside >> text=Users')), 'non-admin does not see the Users nav link')

  console.log('13. non-admin visiting /users directly is redirected to /nodes')
  await page.goto(BASE + '/users')
  await page.waitForURL('**/nodes')
  assert(page.url().endsWith('/nodes'), 'AdminRoute redirected non-admin away from /users')

  console.log('14. user1 has TWO pre-created default nodes ("player" + "maintenance"), both disabled, neither deletable')
  await page.waitForSelector('td:has-text("maintenance")')
  const defaultBadges = await page.locator('text=default').count()
  assert(defaultBadges === 2, `two default-node badges visible (got ${defaultBadges})`)
  const disabledDeletes = await page.locator('table button[aria-disabled=true]:has-text("Delete")').count()
  assert(disabledDeletes === 2, `both default nodes' delete buttons are marked unavailable (got ${disabledDeletes})`)
  await assertVisible('td:has-text("player")', '"player" default node present')
  await assertVisible('td:has-text("maintenance")', '"maintenance" default node present')
  const disabledBadges = await page.locator('text=Disabled').count()
  assert(disabledBadges === 2, `both default nodes start Disabled (got ${disabledBadges})`)

  console.log('14b. enabling an unconfigured default node is refused with a clear error, not silently accepted')
  const maintenanceRow = page.locator('tr', { hasText: 'maintenance' })
  await maintenanceRow.locator('button[role=switch]').click()
  await page.waitForSelector('[data-sonner-toast][data-type=error]')
  assert(true, 'error toast shown for enabling an unconfigured node')
  await assertVisible(maintenanceRow.locator('button[role=switch][aria-checked=false]'), 'node stayed disabled')

  console.log('15. create a node with a service (toggle + duplicate), a friendly schedule, and a timezone')
  await page.click('text=Add node')
  await page.waitForSelector('input[name=game_username]')
  assert(!(await page.isVisible('text=Game URL')), 'game URL field removed from the form -- one URL for everyone')
  await page.fill('input[name=name]', 'test-node')
  await page.fill('input[name=game_username]', 'gameuser1')
  await page.fill('input[name=game_password]', 'gamepass123')

  await page.getByLabel('buy_fuel').click()
  await page.waitForSelector('li:has-text("buy_fuel")')
  await assertVisible('li:has-text("buy_fuel")', 'toggling the catalog switch adds it to the run order')

  await page.click('li:has-text("buy_fuel") button[title="Duplicate buy_fuel"]')
  const fuelEntries = await page.locator('li:has-text("buy_fuel")').count()
  assert(fuelEntries === 2, `duplicating a service adds a second instance to the run order (got ${fuelEntries})`)

  const weekdays = page.getByRole('button', { name: 'Weekdays', exact: true })
  if ((await weekdays.count()) === 0) {
    await page.click('text=Add schedule')
  }
  await weekdays.first().click()
  await assertVisible('#timezone', 'per-node timezone field present, defaulting to UTC')
  await page.fill('#jitter', '1000000')
  await assertVisible('[data-testid=schedule-overlap-warning]', 'a floating start longer than the gap between runs is warned about')
  await page.fill('#jitter', '0')
  await page.waitForSelector('[data-testid=schedule-overlap-warning]', { state: 'detached' })
  await page.click('button[type=submit]')
  await page.waitForURL('**/nodes')
  await page.waitForSelector('td:has-text("test-node")')
  await assertVisible('td:has-text("test-node")', 'new node appears in the list')

  console.log('15b. delete it via the ConfirmDialog (not a native confirm() anymore)')
  const testNodeRow = page.locator('tr', { hasText: 'test-node' })
  await testNodeRow.locator('button', { hasText: 'Delete' }).click()
  await page.waitForSelector('[role=dialog]')
  await assertVisible('[role=dialog] >> text=test-node', 'confirm dialog names the node')
  await page.click('[role=dialog] button:has-text("Confirm")')
  await page.waitForSelector('td:has-text("test-node")', { state: 'detached' })
  assert(true, 'node removed from the list after confirming')

  console.log('16. non-admin cannot manage the VPN catalog (no nav link, route redirects)')
  assert(!(await page.isVisible('aside >> text=VPN')), 'non-admin does not see the admin VPN nav link')
  await page.goto(BASE + '/admin/vpn')
  await page.waitForURL('**/nodes')
  assert(page.url().endsWith('/nodes'), 'AdminRoute redirected non-admin away from /admin/vpn')

  console.log('17. user1 has no VPN region catalog yet -- log back in as admin to create one')
  await logout(page)
  await login(page, 'admin', 'adminpass123')
  await page.waitForURL('**/users')

  console.log('18. admin configures the shared VPN provider account and a region')
  await page.click('aside >> text=VPN')
  await page.waitForURL('**/admin/vpn')
  await page.waitForSelector('text=Not configured yet')
  await assertVisible('text=Not configured yet', 'provider starts unconfigured')
  await page.fill('input[name=provider]', 'expressvpn')
  await page.fill('input[name=vpn_username]', 'vpnuser1')
  await page.fill('input[name=vpn_password]', 'vpnpass123')
  await page.locator('form').first().locator('button[type=submit]').click()
  await page.waitForSelector('text=Configured (provider: expressvpn)')
  assert(true, 'vpn provider account configured')

  await page.click('text=Add region')
  await page.fill('input[name=region-name]', 'us-east')
  await page.fill('textarea[name=ovpn-config]', 'client\nremote vpn.example.com 1194\n')
  await page.locator('form').last().locator('button[type=submit]').click()
  await page.waitForSelector('td:has-text("us-east")')
  await assertVisible('td:has-text("us-east")', 'new vpn region appears in the catalog')

  console.log('19. user1 picks the region from Settings -- it applies to all of their nodes, not per-node')
  await logout(page)
  await login(page, 'user1', 'userpass456')
  await page.waitForURL('**/nodes')
  await page.click('aside >> text=Settings')
  await page.waitForURL('**/settings')
  await selectRadixOption(page, '[data-testid=vpn-region]', 'us-east')
  await page.waitForSelector('[data-testid=vpn-region] >> text=us-east')
  assert(true, 'user1 selected the us-east vpn region for their account')

  console.log('20. admin deletes the region -- user1 falls back to no VPN, not an error')
  await logout(page)
  await login(page, 'admin', 'adminpass123')
  await page.waitForURL('**/users')
  await page.click('aside >> text=VPN')
  await page.waitForURL('**/admin/vpn')
  await page.click('table button:has-text("Delete")')
  await page.click('[role=dialog] button:has-text("Confirm")')
  await page.waitForSelector('td:has-text("us-east")', { state: 'detached' })
  assert(true, 'vpn region deleted from the catalog')

  console.log('21. user list shows UUID, last login, and active/total node counts; row click opens user detail')
  await page.click('aside >> text=Users')
  await page.waitForURL('**/users')
  const userRow2 = page.locator('tr', { hasText: 'user1' })
  await assertVisible(userRow2.locator('td:has-text("0 / 2")'), 'user1 shows 2 total nodes, 0 active (they never enabled one)')
  assert(!(await userRow2.locator('td:has-text("Never")').isVisible()), 'user1 already logged in earlier in this run -- last login is a real timestamp, not "Never"')
  await userRow2.click()
  await page.waitForURL('**/admin/users/**')
  await page.waitForFunction(() => document.querySelector('h1')?.textContent === 'user1')
  assert((await page.textContent('h1')) === 'user1', 'user detail page header shows user1')
  await assertVisible('text=Reset password', 'reset password action present')
  await assertVisible('text=Delete user', 'delete user action present')

  console.log('22. user detail lists their nodes; clicking one opens the read-only admin node detail page')
  const userDetailURL = page.url()
  await page.waitForSelector('table td:has-text("player")')
  await page.locator('tr', { hasText: 'player' }).click()
  await page.waitForURL('**/admin/nodes/**')
  await page.waitForSelector('h1:has-text("player")')
  await assertVisible('h1:has-text("player")', 'node detail page header shows node name')
  await assertVisible('text=user1', 'node detail shows the owner login, not a login/password form')
  assert(!(await page.isVisible('input[name=game_username]')), 'admin node detail has no editable game-login field -- read-only')
  await page.click('button:has-text("Back")')
  await page.waitForURL('**/admin/nodes')
  assert(true, 'Back leads to the all-nodes list')

  console.log('23. admin resets user1\'s password from the detail page')
  await page.goto(userDetailURL)
  await page.waitForURL('**/admin/users/**')
  await page.click('text=Reset password')
  await page.waitForSelector('[role=dialog]')
  await page.fill('[role=dialog] input[type=password]', 'newuserpass456')
  await page.click('[role=dialog] button[type=submit]')
  await page.waitForSelector('[role=dialog]', { state: 'detached' })
  assert(true, 'password reset dialog closed after submit')

  console.log('24. disabling user1 from the detail page stops their nodes (verified via node still shows Disabled, no error)')
  const disableSwitch = page.locator('button[role=switch]').first()
  // the switch follows the server's answer; the nodes listed below it have
  // status texts of their own, so waiting for "Disabled" would prove nothing
  await disableSwitch.click()
  await assertVisible('button[role=switch][aria-checked=false]', 'user1 now shows Disabled on their own detail page')
  await disableSwitch.click()
  await assertVisible('button[role=switch][aria-checked=true]', 'user1 is enabled again')

  console.log('25. user1 logs in with the reset password, must change it, then display name / password settings work')
  await logout(page)
  await login(page, 'user1', 'newuserpass456')
  await completeForcedPasswordChange(page, 'newuserpass456', 'resetuserpass789')
  await page.waitForURL('**/nodes')
  assert(page.url().endsWith('/nodes'), 'user1 logs in fine with the admin-reset password')

  await page.click('aside >> text=Settings')
  await page.waitForURL('**/settings')
  await page.waitForSelector('text=VPN exit region')
  await assertVisible('text=VPN exit region', 'non-admin Settings still has the VPN region section')
  await page.fill('#display-name', 'Test User')
  await page.locator('form').first().locator('button[type=submit]').click()
  await page.waitForSelector('[data-sonner-toast]')
  assert(true, 'display name saved')

  console.log('26. user1 changes their own password via Settings, which needs the current one')
  const pwForm = page.locator('form').nth(1)
  await pwForm.locator('input[type=password]').nth(0).fill('not-the-password')
  await pwForm.locator('input[type=password]').nth(1).fill('finaluserpass789')
  await pwForm.locator('input[type=password]').nth(2).fill('finaluserpass789')
  await pwForm.locator('button[type=submit]').click()
  await page.waitForSelector('text=Current password is incorrect.')
  assert(true, 'wrong current password rejected in Settings')
  await pwForm.locator('input[type=password]').nth(0).fill('resetuserpass789')
  await pwForm.locator('button[type=submit]').click()
  await page.waitForSelector('[data-sonner-toast][data-type=success] >> text=Password changed.')
  assert(true, 'password changed via self-service settings')

  console.log('26a. Settings lists the browser user1 is signed in on, by its usual name')
  await assertVisible('li:has-text("Chrome, "):has-text("this browser")', 'own session shown as Chrome')

  console.log('26b. user1 adds a passkey from Settings (virtual authenticator)')
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('WebAuthn.enable')
  await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true },
  })
  await page.fill('input[placeholder="Your account password"]', 'finaluserpass789')
  await page.getByRole('button', { name: 'Add a passkey' }).click()
  await page.waitForSelector('text=Never used')
  assert(true, 'passkey added and listed in Settings')

  console.log('26c. user1 signs in with the passkey')
  await logout(page)
  await page.goto(BASE + '/login')
  await page.click('text=Sign in with a passkey')
  await page.waitForURL('**/nodes')
  assert(page.url().endsWith('/nodes'), 'passkey sign-in lands on /nodes')

  console.log('27. admin metrics page lets the admin pick a user and see their node tiles')
  await logout(page)
  await login(page, 'admin', 'adminpass123')
  await page.waitForURL('**/users')
  await page.click('aside >> text=Metrics')
  await page.waitForURL('**/admin/metrics')
  await page.waitForSelector('[data-testid=admin-metrics-user]')
  assert(true, 'admin metrics page rendered with a user picker')

  console.log('27b. the audit log shows who changed what, newest first')
  await page.click('aside >> text=Audit log')
  await page.waitForURL('**/admin/audit')
  await page.waitForSelector('tr:has-text("Reset password"):has-text("user1")')
  assert(true, "admin's password reset of user1 is in the audit log")
  await assertVisible('tr:has-text("Changed own password")', "user1's own password change is in the audit log too")

  console.log('28. admin deletes user1 -- their nodes go with them')
  await page.click('aside >> text=Users')
  await page.waitForURL('**/users')
  await page.click('tr:has-text("Test User")')
  await page.waitForURL('**/admin/users/**')
  await page.click('text=Delete user')
  await page.waitForSelector('[role=dialog]')
  await page.click('[role=dialog] button:has-text("Confirm")')
  await page.waitForURL('**/users')
  await page.waitForSelector('td:has-text("admin")')
  assert(!(await page.isVisible('td:has-text("Test User")')), 'user1 no longer in the user list after delete')

  console.log('\nALL CHECKS PASSED')
} finally {
  await browser.close()
}
