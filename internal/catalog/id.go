package catalog

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"math"
)

const alphabet = "0123456789abcdefghjkmnpqrstvwxyz"

// ID is a canonical, library-local token. The containing entity defines its namespace.
type ID string

func EncodeID(number int64) (ID, error) {
	if number <= 0 {
		return "", fmt.Errorf("ID must be a positive signed 64-bit integer")
	}
	var buffer [13]byte
	index := len(buffer)
	for number > 0 {
		index--
		buffer[index] = alphabet[number%32]
		number /= 32
	}
	return ID(buffer[index:]), nil
}

func ParseID(token string) (ID, error) {
	if _, err := ID(token).Int64(); err != nil {
		return "", err
	}
	return ID(token), nil
}

func (id ID) Int64() (int64, error) {
	if len(id) == 0 || len(id) > 13 || id[0] == '0' {
		return 0, fmt.Errorf("noncanonical ID %q", id)
	}
	var number int64
	for _, character := range []byte(id) {
		digit := int64(-1)
		for i := range len(alphabet) {
			if alphabet[i] == character {
				digit = int64(i)
				break
			}
		}
		if digit < 0 || number > (math.MaxInt64-digit)/32 {
			return 0, fmt.Errorf("invalid or overflowing ID %q", id)
		}
		number = number*32 + digit
	}
	return number, nil
}

func (id ID) Value() (driver.Value, error) { return id.Int64() }

func (id *ID) Scan(value any) error {
	number, ok := value.(int64)
	if !ok {
		return fmt.Errorf("invalid stored ID type %T", value)
	}
	encoded, err := EncodeID(number)
	if err == nil {
		*id = encoded
	}
	return err
}

func (id ID) MarshalJSON() ([]byte, error) {
	if _, err := id.Int64(); err != nil {
		return nil, err
	}
	return json.Marshal(string(id))
}

func (id *ID) UnmarshalJSON(data []byte) error {
	var token string
	if err := json.Unmarshal(data, &token); err != nil {
		return err
	}
	parsed, err := ParseID(token)
	if err == nil {
		*id = parsed
	}
	return err
}
