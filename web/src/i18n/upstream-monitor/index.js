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

import i18n from '../i18n';
import en from './en.json';
import zhCN from './zh-CN.json';
import zhTW from './zh-TW.json';
import fr from './fr.json';
import ja from './ja.json';
import ru from './ru.json';
import vi from './vi.json';

// Keep feature translations together so upstream theme/locale merges can move
// this directory and the monitor component without editing the shared catalog.
for (const [language, resource] of Object.entries({
  en,
  'zh-CN': zhCN,
  'zh-TW': zhTW,
  fr,
  ja,
  ru,
  vi,
})) {
  i18n.addResourceBundle(
    language,
    'upstreamMonitor',
    resource.translation,
    true,
    true,
  );
}
