export function login(user: string, password: string): boolean {
  if (!user || !password) {
    return false;
  }
  return password.length > 8;
}
