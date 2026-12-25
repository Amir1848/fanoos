import { Routes } from '@angular/router';
import { authGuard, loginGuard, mobileAuthGuard, mobileLoginGuard } from './core/auth/auth.guard';

export const routes: Routes = [
  {
    path: 'login',
    canActivate: [loginGuard],
    loadComponent: () => import('./features/login/login.component').then((m) => m.LoginComponent),
  },
  {
    path: 'm/login',
    canActivate: [mobileLoginGuard],
    loadComponent: () =>
      import('./features/mobile/mobile-login.component').then((m) => m.MobileLoginComponent),
  },
  {
    path: 'm',
    canActivate: [mobileAuthGuard],
    loadComponent: () =>
      import('./features/mobile/mobile-home.component').then((m) => m.MobileHomeComponent),
  },
  {
    path: 'm/chat',
    canActivate: [mobileAuthGuard],
    loadComponent: () =>
      import('./features/mobile/mobile-chat.component').then((m) => m.MobileChatComponent),
  },
  {
    path: '',
    canActivate: [authGuard],
    loadComponent: () => import('./features/shell/shell.component').then((m) => m.ShellComponent),
    children: [
      { path: '', pathMatch: 'full', redirectTo: 'dashboard' },
      { path: 'tuya', loadComponent: () => import('./features/tuya/tuya.component').then(m => m.TuyaComponent) },
      {
        path: 'dashboard',
        loadComponent: () =>
          import('./features/dashboard/dashboard.component').then((m) => m.DashboardComponent),
      },
      {
        path: 'users',
        loadComponent: () =>
          import('./features/users/users-list.component').then((m) => m.UsersListComponent),
      },
      {
        path: 'users/access',
        loadComponent: () =>
          import('./features/users/user-roles.component').then((m) => m.UserRolesComponent),
      },
      {
        path: 'users/new',
        loadComponent: () =>
          import('./features/users/user-form.component').then((m) => m.UserFormComponent),
      },
      {
        path: 'users/:id',
        loadComponent: () =>
          import('./features/users/user-form.component').then((m) => m.UserFormComponent),
      },
      {
        path: 'roles',
        loadComponent: () =>
          import('./features/roles/roles-list.component').then((m) => m.RolesListComponent),
      },
      {
        path: 'roles/new',
        loadComponent: () =>
          import('./features/roles/role-form.component').then((m) => m.RoleFormComponent),
      },
      {
        path: 'roles/:id',
        loadComponent: () =>
          import('./features/roles/role-form.component').then((m) => m.RoleFormComponent),
      },
      {
        path: 'roles/:id/access',
        loadComponent: () =>
          import('./features/roles/role-access.component').then((m) => m.RoleAccessComponent),
      },
      {
        path: 'environments',
        loadComponent: () =>
          import('./features/environments/environments-list.component').then(
            (m) => m.EnvironmentsListComponent,
          ),
      },
      {
        path: 'environments/new',
        loadComponent: () =>
          import('./features/environments/environment-form.component').then(
            (m) => m.EnvironmentFormComponent,
          ),
      },
      {
        path: 'environments/:id',
        loadComponent: () =>
          import('./features/environments/environment-form.component').then(
            (m) => m.EnvironmentFormComponent,
          ),
      },
      {
        path: 'environments/:id/editor',
        loadComponent: () =>
          import('./features/environments/environment-editor.component').then(
            (m) => m.EnvironmentEditorComponent,
          ),
      },
    ],
  },
  { path: '**', redirectTo: '' },
];
