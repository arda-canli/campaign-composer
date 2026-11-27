package seed

// The tables below are read-only: nothing writes to them after start-up, so
// they carry no mutable state in the sense rules.md §8 means.

// firstNames mixes common Turkish men's and women's names. Gülşahnur is the
// only 9-letter one on purpose: it is the worst case for the 160-character SMS
// limit (C1), and no other name may reach its length.
var firstNames = []string{
	// men
	"Ahmet", "Mehmet", "Mustafa", "Ali", "Hasan", "Hüseyin", "İbrahim", "İsmail", "Yusuf", "Murat",
	"Ömer", "Emre", "Burak", "Can", "Cem", "Kemal", "Okan", "Onur", "Serkan", "Tolga",
	"Volkan", "Barış", "Caner", "Deniz", "Efe", "Eren", "Furkan", "Gökhan", "Hakan", "Kaan",
	"Mert", "Oğuz", "Ozan", "Selim", "Tarık", "Uğur", "Yiğit", "Alperen", "Berkay", "Bilal",
	"Burhan", "Cihan", "Doğan", "Erdem", "Ferhat", "Gürkan", "Harun", "İlker", "Koray", "Levent",
	"Metin", "Necati", "Orhan", "Polat", "Recep", "Sercan", "Taner", "Umut", "Vedat", "Yasin",
	"Zafer", "Sinan", "Samet", "Rıza", "Salih", "Mahmut", "Cengiz", "Erkan", "Fatih", "Halil",
	"Kerem", "Metehan", "Semih", "Talha", "Tuncay", "Ufuk", "Veli", "Yunus", "Kadir", "Ramazan",
	"Süleyman", "Abdullah", "Muhammet", "Emir", "Arda", "Atakan", "Batuhan", "Bora",
	// women
	"Ayşe", "Fatma", "Emine", "Hatice", "Zeynep", "Elif", "Merve", "Büşra", "Esra", "Yasemin",
	"Gamze", "Seda", "Burcu", "Derya", "Özlem", "Tuğba", "Gizem", "Ebru", "Selin", "Ece",
	"Defne", "Irmak", "Naz", "Aslı", "Aylin", "Sevgi", "Nur", "Hülya", "Leyla", "Melek",
	"Sibel", "Pınar", "Sevim", "Nazlı", "Gülay", "Gülizar", "Gülsüm", "Rabia", "Şule", "Cansu",
	"Dilara", "Ceren", "Buse", "Beyza", "Yağmur", "Damla", "Simge", "Sena", "Betül", "Kübra",
	"Zehra", "Songül", "Nihal", "Nilüfer", "Pelin", "Sinem", "Tülay", "Esin", "Ayten", "Güler",
	"Hacer", "İpek", "Cemre", "Ilgın", "Meltem", "Neslihan", "Özge", "Sultan", "Tuba", "Ülkü",
	"Vildan", "Yeliz", "Zerrin", "Şeyma", "Işıl", "Hande", "Gülşen", "İrem", "Nehir", "Ela",
	"Gülşahnur",
}

var lastNames = []string{
	"Yılmaz", "Kaya", "Demir", "Şahin", "Çelik", "Yıldız", "Yıldırım", "Öztürk", "Aydın", "Özdemir",
	"Arslan", "Doğan", "Kılıç", "Aslan", "Çetin", "Kara", "Koç", "Kurt", "Özkan", "Şimşek",
	"Polat", "Korkmaz", "Özcan", "Çakır", "Erdoğan", "Yavuz", "Can", "Acar", "Şen", "Aksoy",
	"Aktaş", "Güneş", "Bulut", "Yalçın", "Türk", "Keskin", "Ünal", "Tekin", "Kaplan", "Karaca",
	"Avcı", "Işık", "Bayrak", "Taş", "Duman", "Sarı", "Tunç", "Özer", "Aksu", "Güler",
	"Erdem", "Ateş", "Başaran", "Uçar", "Soylu", "Özbek", "Çiftçi", "Coşkun", "Eren", "Altun",
	"Yücel", "Bozkurt", "Karataş", "Kalkan", "Gündüz", "Toprak", "Kahraman", "Önal", "Güven", "Akın",
	"Bilgin", "Çakmak", "Sezer", "Tuna", "Ergin", "Uysal", "Aydoğan", "Özgür", "Çınar", "Sönmez",
	"Kandemir", "Tuncer", "Bayram", "Karahan", "Yaman", "Yurt", "Avşar", "Dağ", "Ekinci", "Köse",
	"Mutlu", "Erol", "Kurtuluş", "Turan", "Zengin", "Baran",
}

// city is one place customers live, with its share of the population in
// tenths of a percent and, for the two big metros, its districts.
type city struct {
	name      string
	weight    int
	districts []string
}

// cities is weighted toward İstanbul (35%), then Ankara (12%) and İzmir (9%);
// the rest share the remaining 44%. Weights sum to 1000.
var cities = []city{
	{"İstanbul", 350, []string{
		"Kadıköy", "Beşiktaş", "Şişli", "Üsküdar", "Bakırköy", "Esenyurt", "Ataşehir", "Maltepe", "Kartal",
		"Pendik", "Beylikdüzü", "Fatih", "Sarıyer", "Bağcılar", "Başakşehir", "Ümraniye", "Beyoğlu", "Zeytinburnu",
	}},
	{"Ankara", 120, []string{
		"Çankaya", "Keçiören", "Yenimahalle", "Mamak", "Etimesgut", "Sincan", "Altındağ", "Pursaklar", "Gölbaşı", "Polatlı",
	}},
	{"İzmir", 90, nil},
	{"Bursa", 50, nil},
	{"Antalya", 45, nil},
	{"Adana", 40, nil},
	{"Konya", 40, nil},
	{"Gaziantep", 35, nil},
	{"Kayseri", 30, nil},
	{"Mersin", 30, nil},
	{"Eskişehir", 25, nil},
	{"Diyarbakır", 25, nil},
	{"Samsun", 20, nil},
	{"Denizli", 20, nil},
	{"Trabzon", 20, nil},
	{"Muğla", 15, nil},
	{"Tekirdağ", 15, nil},
	{"Balıkesir", 15, nil},
	{"Sakarya", 15, nil},
}
