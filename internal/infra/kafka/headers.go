package kafka

import "github.com/twmb/franz-go/pkg/kgo"

type headers struct{ record *kgo.Record }

func (h headers) Get(key string) string {
	for _, v := range h.record.Headers {
		if v.Key == key {
			return string(v.Value)
		}
	}
	return ""
}

func (h headers) Set(key, value string) {
	h.record.Headers = append(h.record.Headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
}

func (h headers) Keys() []string {
	keys := make([]string, 0, len(h.record.Headers))
	for _, v := range h.record.Headers {
		keys = append(keys, v.Key)
	}
	return keys
}
