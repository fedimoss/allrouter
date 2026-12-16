/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import { parseStoredUser, usersEqual } from '../../helpers/authSession';

export const reducer = (state, action) => {
  switch (action.type) {
    case 'login':
      if (usersEqual(state.user, action.payload)) {
        return state;
      }
      return {
        ...state,
        user: action.payload,
      };
    case 'logout':
      if (state.user === undefined) {
        return state;
      }
      return {
        ...state,
        user: undefined,
      };

    default:
      return state;
  }
};

function loadCachedUser() {
  try {
    return parseStoredUser(localStorage.getItem('user')) ?? undefined;
  } catch {
    return undefined;
  }
}

export const initialState = {
  user: loadCachedUser(),
};
