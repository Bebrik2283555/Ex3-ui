package portal

type edition struct {
	Names, Openings, Groups, Titles, Descriptions []string
}

var categorySlugs = [...]string{"features", "field-notes", "perspectives"}

var posterPalettes = [...][3]string{
	{"#152447", "#59889d", "#f3b868"},
	{"#28213e", "#8b5574", "#fec2a6"},
	{"#102927", "#4a826a", "#eed38c"},
	{"#283347", "#646fbd", "#dad9fa"},
	{"#462428", "#a95545", "#ffcb7d"},
	{"#19282f", "#64737d", "#afd8d9"},
	{"#332844", "#7169a0", "#f5d4a4"},
}

var catalog = map[string]struct{ English, Russian edition }{
	"cinema": {
		English: edition{
			Names:        []string{"Afterimage", "The Frame Room", "Scene Studies"},
			Openings:     []string{"Short films and the craft behind the frame.", "A journal for people who stay through the credits."},
			Groups:       []string{"Short films", "Behind the camera", "Visual essays"},
			Titles:       []string{"The Last Screening", "A Practiced Light", "Rooms Without Dialogue", "A Seat by the Aisle", "The Color of Evening", "What the Cut Leaves Out"},
			Descriptions: []string{"A small cinema closes for the night and one last reel keeps turning.", "How a few lights can change the feeling of an ordinary room.", "A visual essay on everything a filmmaker can say without words.", "A quiet portrait of an audience seen from inside the auditorium.", "A cinematography study of the blue hour and its shifting palette.", "A look at the scenes that disappear when an edit comes together."},
		},
		Russian: edition{
			Names:        []string{"Послесвечение", "Монтажная", "Кинопробы"},
			Openings:     []string{"Короткий метр и ремесло по ту сторону кадра.", "Журнал для тех, кто остаётся до конца титров."},
			Groups:       []string{"Короткий метр", "За камерой", "Видеоэссе"},
			Titles:       []string{"Последний сеанс", "Работа со светом", "Комнаты без диалогов", "Место у прохода", "Цвет вечера", "Что осталось за кадром"},
			Descriptions: []string{"Маленький кинотеатр закрывается, а последняя катушка всё ещё крутится.", "Как несколько ламп меняют настроение обычной комнаты.", "Рассказ о том, что режиссёр может сказать без слов.", "Тихий портрет зрителей глазами человека в зале.", "Как меняются цвета кадра между закатом и темнотой.", "Что происходит со сценами, от которых отказываются на монтаже."},
		},
	},
	"travel": {
		English: edition{
			Names:        []string{"Elsewhere Journal", "Slow Atlas", "Open Ticket"},
			Openings:     []string{"Postcards and short films from the long way around.", "Journeys shaped by the people and places along the route."},
			Groups:       []string{"Journeys", "City portraits", "Road notes"},
			Titles:       []string{"The Morning Ferry", "A City Before Sunrise", "The Road Over the Pass", "Islands in the Mist", "The Market at Closing", "A Window Seat North"},
			Descriptions: []string{"An early crossing follows the familiar route of a working harbor.", "The streets belong to bakers and tram drivers for an hour before dawn.", "A mountain crossing traced through roadside stops and changing weather."},
		},
		Russian: edition{
			Names:        []string{"Где-то там", "Медленный атлас", "Открытый билет"},
			Openings:     []string{"Кинооткрытки о путешествиях в обход коротких маршрутов.", "Видеожурнал о дорогах, местах и встречах в пути."},
			Groups:       []string{"Путешествия", "Портреты городов", "Дорожные заметки"},
			Titles:       []string{"Утренний паром", "Город до рассвета", "Дорога через перевал", "Острова в тумане", "Рынок перед закрытием", "Место у окна на север"},
			Descriptions: []string{"Ранний рейс по привычному маршруту рабочего порта.", "За час до рассвета улицы принадлежат пекарям и водителям трамваев.", "Горная дорога с придорожными остановками и переменчивой погодой."},
		},
	},
	"music": {
		English: edition{
			Names:        []string{"Room Tone", "Side Two", "Open Rehearsal"},
			Openings:     []string{"Sessions, studio visits and the people behind the sound.", "An independent journal about making and listening to music."},
			Groups:       []string{"Live sessions", "In the studio", "Sound essays"},
			Titles:       []string{"First Take at Dusk", "How the Room Sounds", "Anatomy of a Bass Line", "Songs from the Stairwell", "Two Mics and a Piano", "Listening Between the Notes"},
			Descriptions: []string{"An intimate performance recorded as the daylight fades.", "A studio visit about microphones, surfaces and the sound of a room.", "A few bars of music reveal the choices behind an arrangement."},
		},
		Russian: edition{
			Names:        []string{"Звук комнаты", "Сторона Б", "Открытая репетиция"},
			Openings:     []string{"Живые сессии, студии и люди, которые создают звук.", "Независимый журнал о том, как делают и слушают музыку."},
			Groups:       []string{"Живые сессии", "В студии", "Звуковые эссе"},
			Titles:       []string{"Первый дубль в сумерках", "Как звучит комната", "Анатомия басовой партии", "Песни с лестничной клетки", "Два микрофона и рояль", "Между нотами"},
			Descriptions: []string{"Камерная сессия, записанная на исходе дня.", "Микрофоны, материалы и акустика в одной небольшой студии.", "Несколько тактов раскрывают устройство аранжировки."},
		},
	},
	"nature": {
		English: edition{
			Names:        []string{"Stillwater", "Wild Field", "Earth Almanac"},
			Openings:     []string{"Patient observations from landscapes and living places.", "A field journal for the things that change when we slow down."},
			Groups:       []string{"Landscapes", "Field observations", "Natural cycles"},
			Titles:       []string{"The River in Winter", "Under the Fallen Tree", "A Season at the Waterline", "Mist Moves Uphill", "Birdsong at First Light", "Life After the Rain"},
			Descriptions: []string{"Weather and wildlife at the quiet edge of a familiar landscape.", "A closer look at the life gathered in the smallest spaces.", "The changes a place reveals across repeated visits."},
		},
		Russian: edition{
			Names:        []string{"Тихая вода", "Дикое поле", "Земной альманах"},
			Openings:     []string{"Неспешные наблюдения за природой в коротких фильмах.", "Полевой журнал о вещах, которые замечаешь, когда замедляешься."},
			Groups:       []string{"Пейзажи", "Наблюдения", "Природные циклы"},
			Titles:       []string{"Река зимой", "Под упавшим деревом", "Сезон у кромки воды", "Туман идёт в гору", "Птицы на рассвете", "Жизнь после дождя"},
			Descriptions: []string{"Погода и животные на тихой окраине знакомого пейзажа.", "Жизнь, которая помещается на нескольких сантиметрах земли.", "Заметки об одном месте, сделанные в разные дни."},
		},
	},
	"tech": {
		English: edition{
			Names:        []string{"Circuit Notes", "Open Workshop", "Small Machines"},
			Openings:     []string{"Films about making, repairing and understanding things.", "Inside the workshops where everyday objects take shape."},
			Groups:       []string{"Workshop films", "Design details", "Tools and ideas"},
			Titles:       []string{"Inside the Repair Bench", "The Shape of a Switch", "Machines that Draw", "A Workshop for Broken Things", "What a Knob Can Tell You", "A Better Measuring Tool"},
			Descriptions: []string{"A close view of the tools and habits behind skilled bench work.", "An everyday object examined from its first sketch to its final shape.", "An experiment in what happens when a tool meets an unexpected problem."},
		},
		Russian: edition{
			Names:        []string{"По схеме", "Открытая мастерская", "Малые машины"},
			Openings:     []string{"Фильмы о том, как вещи делают, чинят и изучают.", "Видеожурнал из мастерских, где рождаются привычные предметы."},
			Groups:       []string{"Мастерские", "Детали дизайна", "Инструменты и идеи"},
			Titles:       []string{"За ремонтным столом", "Форма выключателя", "Машины, которые рисуют", "Мастерская сломанных вещей", "О чём говорит ручка", "Как измерить точнее"},
			Descriptions: []string{"Рассматриваем инструменты и привычки опытного мастера.", "Знакомый предмет от первого эскиза до готовой формы.", "Эксперимент с инструментом и задачей, для которой он не задумывался."},
		},
	},
	"sport": {
		English: edition{
			Names:        []string{"The Training Ground", "Common Pace", "Touchline Journal"},
			Openings:     []string{"The lives, routines and places behind how we move.", "Short documentaries about sport beyond the scoreboard."},
			Groups:       []string{"Athlete portraits", "Practice", "Local sport"},
			Titles:       []string{"Before the Starting Line", "The Empty Court", "Sunday at the Track", "The Runner at Dawn", "A Hundred Repetitions", "A Field for Everyone"},
			Descriptions: []string{"A portrait of an athlete and the rituals that shape an ordinary training day.", "Small adjustments and repeated movements in a quiet practice session.", "A neighborhood meets around a shared space and a familiar game."},
		},
		Russian: edition{
			Names:        []string{"Тренировочное поле", "Общий темп", "Боковая линия"},
			Openings:     []string{"Люди, места и привычки, из которых складывается спорт.", "Короткая документалистика о спорте за пределами табло."},
			Groups:       []string{"Портреты", "Тренировки", "Дворовый спорт"},
			Titles:       []string{"До стартовой черты", "Пустая площадка", "Воскресенье на стадионе", "Бегун на рассвете", "Сто повторений", "Поле для всех"},
			Descriptions: []string{"Портрет спортсмена и его повседневных ритуалов на тренировке.", "Повторения и небольшие поправки в ходе обычного занятия.", "Как знакомая игра собирает людей из одного района."},
		},
	},
	"culture": {
		English: edition{
			Names:        []string{"Common Objects", "Open Archive", "The Small Museum"},
			Openings:     []string{"Films about makers, objects and the places that hold their stories.", "An independent journal of art, places and everyday culture."},
			Groups:       []string{"Maker portraits", "Places and objects", "Visual culture"},
			Titles:       []string{"Hands at the Kiln", "The Museum at Closing", "Reading a Street Sign", "A Table Full of Type", "Rooms for Listening", "The City in Postcards"},
			Descriptions: []string{"A maker walks us through the work that fills a small studio.", "An unhurried visit to a place and the things it keeps.", "A short essay about a detail of public life we usually pass by."},
		},
		Russian: edition{
			Names:        []string{"Привычные вещи", "Открытый архив", "Маленький музей"},
			Openings:     []string{"Фильмы о мастерах, предметах и местах, где живут их истории.", "Независимый журнал об искусстве и повседневной культуре."},
			Groups:       []string{"Портреты мастеров", "Места и предметы", "Визуальная культура"},
			Titles:       []string{"Руки у печи", "Музей перед закрытием", "Как читать вывески", "Стол, полный литер", "Залы для слушания", "Город в открытках"},
			Descriptions: []string{"Мастер показывает, чем живёт его небольшая студия.", "Неспешный визит в место, которое хранит историю вещей.", "Эссе о незаметной детали общественной жизни."},
		},
	},
}
