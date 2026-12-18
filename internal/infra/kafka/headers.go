package kafka

import "github.com/twmb/franz-go/pkg/kgo"

type headers struct{ record *kgo.Record }

func (h headers) Get(key string) string {
	for _, header := range h.record.Headers {
		if header.Key == key {
			return string(header.Value)
		}
	}

	return ""
}

func (h headers) Set(key, value string) {
	for i, header := range h.record.Headers {
		if header.Key == key {
			h.record.Headers[i].Value = []byte(value)
			return
		}
	}
	h.record.Headers = append(h.record.Headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
}
