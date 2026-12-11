import { expect, test } from '@playwright/test';

test('AID-15: Licencia y Respaldos siguen consultando hasta que vence la sesión inactiva', async ({ page, context }) => {
  test.skip(process.env.AIDEX_E2E_SHORT_IDLE !== '1', 'El caso usa el entorno de prueba con un minuto de inactividad.');
  test.setTimeout(110_000);
  await page.goto('/login');
  await page.getByLabel('Usuario', { exact: true }).fill('admin-e2e');
  await page.getByLabel('Contraseña', { exact: true }).fill('Browser-fixture-password-2026');
  await page.getByRole('button', { name: 'Entrar', exact: true }).click();
  await expect(page.getByRole('link', { name: 'Licencia', exact: true })).toBeVisible();
  await page.getByRole('link', { name: 'Licencia', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Licencia de AIDEX' })).toBeVisible();

  const backup = await context.newPage();
  await backup.goto('/admin/backups');
  await expect(backup.getByRole('heading', { name: 'Respaldos y restauración', exact: true })).toBeVisible();
  const licensePoll = page.waitForResponse(response => response.url().endsWith('/api/v1/license') && response.status() === 200, { timeout: 40_000 });
  const backupPoll = backup.waitForResponse(response => response.url().endsWith('/api/v1/backups') && response.status() === 200, { timeout: 10_000 });
  let activity = 0;
  context.on('request', request => {
    if (request.url().endsWith('/api/v1/auth/activity')) activity++;
  });
  await Promise.all([licensePoll, backupPoll]);
  await Promise.all([
    expect(page.getByRole('heading', { name: 'Iniciar sesión' })).toBeVisible({ timeout: 65_000 }),
    expect(backup.getByRole('heading', { name: 'Iniciar sesión' })).toBeVisible({ timeout: 65_000 }),
  ]);
  expect(activity).toBe(0);
});
