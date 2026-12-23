import {describe,expect,it} from 'vitest';
import {formatSecondsHuman,nextSettingsTab,settingsTabs,statisticBytes,statisticBytesCompact,statisticCount,statisticInteger} from './settingsNavigation';

describe('Settings navigation and exact statistics units',()=>{
  it('implements wrapping horizontal tab navigation and Home/End without capturing ordinary keys',()=>{
    expect(nextSettingsTab('overview','ArrowLeft')).toBe('server');
    expect(nextSettingsTab('server','ArrowRight')).toBe('overview');
    for(const tab of settingsTabs){
      expect(nextSettingsTab(tab.id,'Home')).toBe('overview');
      expect(nextSettingsTab(tab.id,'End')).toBe('server');
      expect(nextSettingsTab(tab.id,'Tab')).toBeNull();
      expect(nextSettingsTab(tab.id,'Escape')).toBeNull();
    }
    expect(nextSettingsTab('storage','ArrowRight')).toBe('appearance');
    expect(nextSettingsTab('appearance','ArrowRight')).toBe('drive');
  });
  it('preserves exact bytes and counts beyond JavaScript number precision',()=>{
    expect(statisticCount('9007199254740993')).toBe('9,007,199,254,740,993');
    expect(statisticBytes('0')).toBe('0 B');
    expect(statisticBytes('1023')).toBe('1,023 B');
    expect(statisticBytes('1024')).toBe('1,024 B (1.00 KiB)');
    expect(statisticBytes('1048576')).toBe('1,048,576 B (1.00 MiB)');
    expect(statisticBytes('9223372036854775807')).toBe('9,223,372,036,854,775,807 B (7.99 EiB)');
    expect(statisticBytesCompact('0')).toBe('0 B');
    expect(statisticBytesCompact('1048576')).toBe('1.00 MiB');
    expect(formatSecondsHuman('3600')).toBe('1 hour');
    expect(formatSecondsHuman('86400')).toBe('1 day');
    expect(formatSecondsHuman('2592000')).toBe('30 days');
    expect(formatSecondsHuman('90')).toBe('90 s');
    expect(formatSecondsHuman('')).toBe('');
  });
  it('rejects invalid counters instead of silently reporting zero or rounding',()=>{
    for(const value of ['','-1','1.2','01','1e3','NaN',' 1','9223372036854775808','999999999999999999999999']){
      expect(()=>statisticInteger(value)).toThrow();
    }
  });
});
